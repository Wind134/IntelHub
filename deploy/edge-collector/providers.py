"""Multi-source A-share data providers (AKShare primary + BaoStock fallback) with exponential backoff."""

from __future__ import annotations

from datetime import datetime, timedelta, timezone
import json
import time
from typing import Any, Callable, Dict, List, Optional
from urllib import request

CN_TZ = timezone(timedelta(hours=8))


class RateLimitError(RuntimeError):
    """Signals upstream throttle/rate-limit to trigger exponential backoff & failover."""


def run_with_backoff(
    fn: Callable[[], List[Dict[str, Any]]],
    max_attempts: int = 3,
    base_delay_sec: float = 1.0,
    sleep_fn: Optional[Callable[[float], None]] = None,
) -> List[Dict[str, Any]]:
    slp = sleep_fn or time.sleep
    last_exc: Optional[Exception] = None
    for attempt in range(max_attempts):
        try:
            return fn()
        except RateLimitError as exc:
            last_exc = exc
            if attempt + 1 < max_attempts:
                slp(base_delay_sec * (2 ** attempt))
        except Exception as exc:
            last_exc = exc
            if attempt + 1 < max_attempts:
                slp(base_delay_sec * (2 ** attempt))
    assert last_exc is not None
    raise last_exc


class CNDataRouter:
    """Fetches raw unadjusted CN 1m bars from primary (AKShare) with automatic BaoStock fallback."""

    def __init__(
        self,
        primary_fn: Callable[[List[str]], List[Dict[str, Any]]],
        fallback_fn: Optional[Callable[[List[str]], List[Dict[str, Any]]]] = None,
        sleep_fn: Optional[Callable[[float], None]] = None,
    ) -> None:
        self.primary_fn = primary_fn
        self.fallback_fn = fallback_fn
        self.sleep_fn = sleep_fn or time.sleep

    def fetch_bars(self, symbols: List[str]) -> List[Dict[str, Any]]:
        try:
            bars = run_with_backoff(
                lambda: self.primary_fn(symbols),
                max_attempts=3,
                base_delay_sec=1.0,
                sleep_fn=self.sleep_fn,
            )
            if bars:
                return _ensure_unadjusted(bars, source="primary")
        except Exception:
            if self.fallback_fn is None:
                raise
        if self.fallback_fn is not None:
            bars = run_with_backoff(
                lambda: self.fallback_fn(symbols),
                max_attempts=2,
                base_delay_sec=1.0,
                sleep_fn=self.sleep_fn,
            )
            return _ensure_unadjusted(bars, source="fallback")
        return []


def _ensure_unadjusted(bars: List[Dict[str, Any]], source: str) -> List[Dict[str, Any]]:
    out: List[Dict[str, Any]] = []
    for b in bars:
        item = dict(b)
        item["adjusted"] = False
        item.setdefault("timeframe", "1m")
        item.setdefault("source", source)
        out.append(item)
    return out


def _strip_cn_prefix(sym: str) -> str:
    raw = sym.strip().upper()
    if raw.startswith("CN:"):
        raw = raw.split(":", 1)[1]
    return raw


def _to_baostock_code(sym: str) -> str:
    body = _strip_cn_prefix(sym)
    if "." in body:
        code, exch = body.split(".", 1)
        return f"{exch.lower()}.{code}"
    return body


def parse_cn_timestamp_ms(raw: str, fmt: str = "") -> int:
    """Parses naive China Standard Time (UTC+8) timestamps to UTC epoch milliseconds."""
    text = raw.strip()
    if not text:
        return int(datetime.now(CN_TZ).timestamp() * 1000)
    dt = datetime.strptime(text, fmt) if fmt else datetime.fromisoformat(text)
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=CN_TZ)
    return int(dt.timestamp() * 1000)


def make_akshare_provider() -> Callable[[List[str]], List[Dict[str, Any]]]:  # pragma: no cover
    """Returns a lazy AKShare 1m raw unadjusted provider callable for CN-Edge."""

    def _fetch(symbols: List[str]) -> List[Dict[str, Any]]:
        try:
            import akshare as ak  # type: ignore
        except ImportError as exc:
            raise RuntimeError("akshare not installed") from exc

        bars: List[Dict[str, Any]] = []
        for sym in symbols:
            body = _strip_cn_prefix(sym)
            code = body.split(".", 1)[0]
            try:
                df = ak.stock_zh_a_hist_min_em(symbol=code, period="1", adjust="")
            except Exception as exc:
                msg = str(exc).lower()
                if "429" in msg or "rate" in msg or "freq" in msg:
                    raise RateLimitError(f"akshare throttled: {exc}") from exc
                raise
            if df is None or len(df) == 0:
                continue
            row = df.iloc[-1]
            ts_str = str(row.get("时间", ""))
            bars.append(
                {
                    "symbol": f"CN:{body}",
                    "timeframe": "1m",
                    "close_time_ms": parse_cn_timestamp_ms(ts_str),
                    "open": float(row["开盘"]),
                    "high": float(row["最高"]),
                    "low": float(row["最低"]),
                    "close": float(row["收盘"]),
                    "volume": float(row.get("成交量", 0.0) or 0.0),
                    "turnover": float(row.get("成交额", 0.0) or 0.0),
                    "adjusted": False,
                    "source": "akshare",
                }
            )
        return bars

    return _fetch


def parse_tushare_rt_min_rows(canon_sym: str, payload: Dict[str, Any]) -> List[Dict[str, Any]]:
    """Parses Tushare Pro rt_min JSON payload into unadjusted 1m bars marked `edge-tushare`."""
    if int(payload.get("code", -1) or 0) != 0:
        raise RuntimeError(f"tushare code={payload.get('code')} msg={payload.get('msg')}")
    data = payload.get("data") or {}
    fields = [str(f).lower() for f in (data.get("fields") or [])]
    items = data.get("items") or []
    col = {name: i for i, name in enumerate(fields)}
    t_idx = col.get("time", col.get("trade_time"))
    if t_idx is None:
        return []
    out: List[Dict[str, Any]] = []
    for row in items:
        if t_idx >= len(row) or not row[t_idx]:
            continue
        ts_text = str(row[t_idx]).strip()
        ts_ms = parse_cn_timestamp_ms(ts_text[:19])
        o = float(row[col["open"]])
        h = float(row[col["high"]])
        l = float(row[col["low"]])
        c = float(row[col["close"]])
        v = float(row[col["vol"]] or 0.0) if "vol" in col else 0.0
        amt = float(row[col["amount"]] or 0.0) if "amount" in col else 0.0
        if o <= 0 or h <= 0 or l <= 0 or c <= 0:
            continue
        out.append(
            {
                "symbol": canon_sym,
                "timeframe": "1m",
                "close_time_ms": ts_ms,
                "open": o,
                "high": max(h, o, c),
                "low": min(l, o, c),
                "close": c,
                "volume": max(0.0, v),
                "turnover": max(0.0, amt),
                "adjusted": False,
                "source": "edge-tushare",
            }
        )
    return out


def make_tushare_provider(
    token: str,
    endpoint: str = "https://api.tushare.pro",
    timeout: float = 10.0,
) -> Callable[[List[str]], List[Dict[str, Any]]]:  # pragma: no cover
    """Returns a Tushare Pro rt_min provider callable for domestic CN-Edge nodes."""
    tok = token.strip()

    def _fetch(symbols: List[str]) -> List[Dict[str, Any]]:
        if not tok:
            raise RuntimeError("TUSHARE_TOKEN not configured")
        bars: List[Dict[str, Any]] = []
        for sym in symbols:
            body = _strip_cn_prefix(sym)
            canon = f"CN:{body}"
            payload = json.dumps(
                {"api_name": "rt_min", "token": tok, "params": {"ts_code": body, "freq": "1MIN"}}
            ).encode("utf-8")
            req = request.Request(
                endpoint,
                data=payload,
                method="POST",
                headers={"Content-Type": "application/json"},
            )
            with request.urlopen(req, timeout=timeout) as resp:
                parsed = json.loads(resp.read().decode("utf-8"))
                bars.extend(parse_tushare_rt_min_rows(canon, parsed))
        return bars

    return _fetch


def _to_tencent_code(sym: str) -> str:
    body = _strip_cn_prefix(sym)
    if "." in body:
        code, exch = body.split(".", 1)
        return f"{exch.lower()}{code}"
    return f"sh{body}" if body.startswith(("5", "6", "9")) else f"sz{body}"


def parse_tencent_mkline_rows(canon_sym: str, raw_text: str) -> List[Dict[str, Any]]:
    """Parses Tencent mkline m1 payload ([time, open, close, high, low, volume_lots]) to unadjusted 1m bars."""
    text = raw_text.strip()
    if "=" in text and not text.startswith("{"):
        text = text.split("=", 1)[1].strip()
    payload = json.loads(text)
    data = payload.get("data") or {}
    tx_key = _to_tencent_code(canon_sym)
    sym_obj = data.get(tx_key)
    if not isinstance(sym_obj, dict):
        # Fall back to the first matching dict entry in data if casing/prefix differs.
        for val in data.values():
            if isinstance(val, dict) and "m1" in val:
                sym_obj = val
                break
    rows = (sym_obj or {}).get("m1") or []
    out: List[Dict[str, Any]] = []
    for r in rows:
        if not isinstance(r, list) or len(r) < 6:
            continue
        ts_str = str(r[0]).strip()
        if len(ts_str) < 12:
            continue
        ts_ms = parse_cn_timestamp_ms(ts_str[:12], "%Y%m%d%H%M")
        o = float(r[1])
        c = float(r[2])
        h = float(r[3])
        l = float(r[4])
        v = float(r[5] or 0.0) * 100.0
        if o <= 0 or h <= 0 or l <= 0 or c <= 0:
            continue
        out.append(
            {
                "symbol": canon_sym,
                "timeframe": "1m",
                "close_time_ms": ts_ms,
                "open": o,
                "high": max(h, o, c),
                "low": min(l, o, c),
                "close": c,
                "volume": max(0.0, v),
                "turnover": 0.0,
                "adjusted": False,
                "source": "edge-tencent",
            }
        )
    return out


def make_tencent_provider(timeout: float = 8.0) -> Callable[[List[str]], List[Dict[str, Any]]]:  # pragma: no cover
    """Returns a stdlib-only Tencent Finance mkline 1m provider callable for CN-Edge nodes."""

    def _fetch(symbols: List[str]) -> List[Dict[str, Any]]:
        bars: List[Dict[str, Any]] = []
        for sym in symbols:
            body = _strip_cn_prefix(sym)
            canon = f"CN:{body}"
            tx_key = _to_tencent_code(canon)
            url = f"https://ifzq.gtimg.cn/appstock/app/kline/mkline?param={tx_key},m1,,60"
            req = request.Request(url, headers={"User-Agent": "Mozilla/5.0"})
            with request.urlopen(req, timeout=timeout) as resp:
                raw = resp.read().decode("utf-8", errors="ignore")
                bars.extend(parse_tencent_mkline_rows(canon, raw))
        return bars

    return _fetch


def make_baostock_provider() -> Callable[[List[str]], List[Dict[str, Any]]]:  # pragma: no cover
    """Returns a lazy BaoStock unadjusted fallback provider callable for CN-Edge."""

    def _fetch(symbols: List[str]) -> List[Dict[str, Any]]:
        try:
            import baostock as bs  # type: ignore
        except ImportError as exc:
            raise RuntimeError("baostock not installed") from exc

        lg = bs.login()
        if lg.error_code != "0":
            raise RuntimeError(f"baostock login failed: {lg.error_msg}")
        bars: List[Dict[str, Any]] = []
        try:
            today = datetime.now(CN_TZ).strftime("%Y-%m-%d")
            for sym in symbols:
                body = _strip_cn_prefix(sym)
                bs_code = _to_baostock_code(sym)
                rs = bs.query_history_k_data_plus(
                    bs_code,
                    "date,time,open,high,low,close,volume,amount",
                    start_date=today,
                    end_date=today,
                    frequency="5",
                    adjustflag="3",
                )
                rows = []
                while rs.error_code == "0" and rs.next():
                    rows.append(rs.get_row_data())
                if not rows:
                    continue
                last = rows[-1]
                bars.append(
                    {
                        "symbol": f"CN:{body}",
                        "timeframe": "5m",
                        "close_time_ms": parse_cn_timestamp_ms(last[1][:14], "%Y%m%d%H%M%S"),
                        "open": float(last[2]),
                        "high": float(last[3]),
                        "low": float(last[4]),
                        "close": float(last[5]),
                        "volume": float(last[6] or 0.0),
                        "turnover": float(last[7] or 0.0),
                        "adjusted": False,
                        "source": "baostock_5m",
                    }
                )
        finally:
            bs.logout()
        return bars

    return _fetch
