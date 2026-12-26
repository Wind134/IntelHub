"""Pure-stdlib historical 30m crypto candle & funding rate fetcher with disk cache."""

from __future__ import annotations

import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request
from typing import Any, Dict, List

BINANCE_DATA_URL = "https://data-api.binance.vision/api/v3/klines"
OKX_HISTORY_URL = "https://www.okx.com/api/v5/market/history-candles"
OKX_CANDLES_URL = "https://www.okx.com/api/v5/market/candles"
OKX_FUNDING_URL = "https://www.okx.com/api/v5/public/funding-rate-history"

USER_AGENT = "IntelHub-QuantLab/1.0"
BAR_30M_MS = 30 * 60 * 1000
INTERVAL_MS_MAP = {
    "30m": 30 * 60 * 1000,
    "4h": 4 * 3600 * 1000,
    "1d": 24 * 3600 * 1000,
}
OKX_BAR_MAP = {
    "30m": "30m",
    "4h": "4H",
    "1d": "1D",
}


def _http_get_json(url: str, timeout: float = 15.0, retries: int = 2) -> Any:
    last_err: Exception | None = None
    for attempt in range(retries + 1):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except (urllib.error.URLError, TimeoutError, json.JSONDecodeError) as exc:
            last_err = exc
            if attempt < retries:
                time.sleep(0.5 * (attempt + 1))
    raise RuntimeError(f"GET {url} failed: {last_err}")


def _to_okx_spot(symbol: str) -> str:
    s = symbol.upper().replace("/", "").replace("-", "")
    if s.endswith("USDT"):
        return f"{s[:-4]}-USDT"
    return s


def _to_okx_swap(symbol: str) -> str:
    return f"{_to_okx_spot(symbol)}-SWAP"


def _fetch_binance_klines(symbol: str, interval: str, target_bars: int, now_ms: int) -> List[Dict[str, Any]]:
    sym = symbol.upper().replace("/", "").replace("-", "")
    end_ms = now_ms - 1
    by_open: Dict[int, Dict[str, Any]] = {}
    max_pages = max(2, (target_bars // 900) + 4)

    for _ in range(max_pages):
        params = urllib.parse.urlencode({
            "symbol": sym,
            "interval": interval,
            "limit": "1000",
            "endTime": str(end_ms),
        })
        rows = _http_get_json(f"{BINANCE_DATA_URL}?{params}")
        if not isinstance(rows, list) or not rows:
            break

        oldest_open = None
        added = 0
        for row in rows:
            open_ms = int(row[0])
            close_ms = int(row[6])
            if close_ms > now_ms:
                continue
            if oldest_open is None or open_ms < oldest_open:
                oldest_open = open_ms
            if open_ms not in by_open:
                by_open[open_ms] = {
                    "open_time_ms": open_ms,
                    "close_time_ms": close_ms,
                    "open": float(row[1]),
                    "high": float(row[2]),
                    "low": float(row[3]),
                    "close": float(row[4]),
                    "volume": float(row[5]),
                    "quote_volume": float(row[7]),
                    "taker_buy_base_vol": float(row[9]),
                    "source": "binance_vision",
                }
                added += 1

        if len(by_open) >= target_bars or oldest_open is None or len(rows) < 2 or added == 0:
            break
        end_ms = oldest_open - 1
        time.sleep(0.12)

    bars = sorted(by_open.values(), key=lambda b: b["open_time_ms"])
    return bars[-target_bars:]


def _fetch_okx_klines(symbol: str, interval: str, target_bars: int, now_ms: int) -> List[Dict[str, Any]]:
    inst = _to_okx_spot(symbol)
    bar_ms = INTERVAL_MS_MAP.get(interval, BAR_30M_MS)
    okx_bar = OKX_BAR_MAP.get(interval, "30m")
    by_open: Dict[int, Dict[str, Any]] = {}
    after: str | None = None
    max_pages = max(4, (target_bars // 90) + 6)

    for page in range(max_pages):
        base = OKX_CANDLES_URL if page == 0 else OKX_HISTORY_URL
        query: Dict[str, str] = {"instId": inst, "bar": okx_bar, "limit": "100"}
        if after:
            query["after"] = after
        payload = _http_get_json(f"{base}?{urllib.parse.urlencode(query)}")
        rows = payload.get("data", []) if isinstance(payload, dict) else []
        if not rows:
            break

        oldest_open = None
        for row in rows:
            open_ms = int(row[0])
            close_ms = open_ms + bar_ms - 1
            if close_ms > now_ms:
                continue
            vol = float(row[5])
            if oldest_open is None or open_ms < oldest_open:
                oldest_open = open_ms
            if open_ms not in by_open:
                by_open[open_ms] = {
                    "open_time_ms": open_ms,
                    "close_time_ms": close_ms,
                    "open": float(row[1]),
                    "high": float(row[2]),
                    "low": float(row[3]),
                    "close": float(row[4]),
                    "volume": vol,
                    "quote_volume": float(row[7]) if len(row) > 7 else vol * float(row[4]),
                    "taker_buy_base_vol": 0.5 * vol,
                    "source": "okx_spot",
                }
        if len(by_open) >= target_bars or oldest_open is None:
            break
        after = str(oldest_open)
        time.sleep(0.12)

    bars = sorted(by_open.values(), key=lambda b: b["open_time_ms"])
    return bars[-target_bars:]


def fetch_crypto_dataset(
    symbol: str,
    interval: str = "30m",
    bars_count: int = 4320,
    cache_dir: str | None = None,
    force_refresh: bool = False,
    include_funding: bool = True,
) -> List[Dict[str, Any]]:
    """Load closed crypto candles for interval in {30m, 4h, 1d}, using disk cache if available."""
    if interval not in INTERVAL_MS_MAP:
        raise ValueError(f"unsupported interval: {interval}")
    norm_sym = symbol.upper().replace("/", "").replace("-", "")
    cache_path = os.path.join(cache_dir, f"{norm_sym}_{interval}_{bars_count}.json") if cache_dir else None

    if cache_path and not force_refresh and os.path.exists(cache_path):
        with open(cache_path, "r", encoding="utf-8") as fh:
            cached = json.load(fh)
        if isinstance(cached, list) and len(cached) >= min(bars_count, 500):
            return cached

    now_ms = int(time.time() * 1000)
    try:
        bars = _fetch_binance_klines(norm_sym, interval, bars_count, now_ms)
        if len(bars) < min(bars_count, 500):
            raise RuntimeError(f"binance returned only {len(bars)} bars for {norm_sym} {interval}")
    except Exception:
        bars = _fetch_okx_klines(norm_sym, interval, bars_count, now_ms)

    if not bars:
        raise RuntimeError(f"no {interval} bars fetched for {norm_sym}")

    if include_funding:
        try:
            funding_rows = fetch_okx_funding_history(norm_sym, int(bars[0]["open_time_ms"]))
        except Exception:
            funding_rows = []
        merged = attach_funding_rates_causal(bars, funding_rows)
    else:
        merged = bars

    if cache_path:
        os.makedirs(cache_dir, exist_ok=True)
        with open(cache_path, "w", encoding="utf-8") as fh:
            json.dump(merged, fh, ensure_ascii=False)
    return merged


def fetch_okx_funding_history(symbol: str, min_open_ms: int, max_pages: int = 8) -> List[Dict[str, Any]]:
    """Fetch 8h historical funding rates from OKX public swap endpoint."""
    inst = _to_okx_swap(symbol)
    by_ts: Dict[int, float] = {}
    after: str | None = None

    for _ in range(max_pages):
        query: Dict[str, str] = {"instId": inst, "limit": "100"}
        if after:
            query["after"] = after
        payload = _http_get_json(f"{OKX_FUNDING_URL}?{urllib.parse.urlencode(query)}")
        rows = payload.get("data", []) if isinstance(payload, dict) else []
        if not rows:
            break
        oldest_ts = None
        for row in rows:
            ts = int(row["fundingTime"])
            rate = float(row["fundingRate"])
            by_ts[ts] = rate
            if oldest_ts is None or ts < oldest_ts:
                oldest_ts = ts
        if oldest_ts is None or oldest_ts <= min_open_ms - 8 * 3600 * 1000:
            break
        after = str(oldest_ts)
        time.sleep(0.12)

    return [{"funding_time_ms": ts, "funding_rate": by_ts[ts]} for ts in sorted(by_ts.keys())]


def attach_funding_rates_causal(bars: List[Dict[str, Any]], funding_rows: List[Dict[str, Any]]) -> List[Dict[str, Any]]:
    """Attach latest settled funding rate with funding_time_ms <= bar.open_time_ms (no look-ahead)."""
    ordered_funding = sorted(funding_rows, key=lambda r: int(r["funding_time_ms"]))
    out: List[Dict[str, Any]] = []
    fi = 0
    latest_rate = 0.0
    for bar in bars:
        open_ms = int(bar["open_time_ms"])
        while fi < len(ordered_funding) and int(ordered_funding[fi]["funding_time_ms"]) <= open_ms:
            latest_rate = float(ordered_funding[fi]["funding_rate"])
            fi += 1
        copied = dict(bar)
        copied["funding_rate"] = latest_rate
        out.append(copied)
    return out


def fetch_crypto_30m_dataset(
    symbol: str,
    bars_count: int = 4320,
    cache_dir: str | None = None,
    force_refresh: bool = False,
) -> List[Dict[str, Any]]:
    """Backward-compatible wrapper to load closed 30m candles + causal funding rates."""
    return fetch_crypto_dataset(
        symbol=symbol,
        interval="30m",
        bars_count=bars_count,
        cache_dir=cache_dir,
        force_refresh=force_refresh,
        include_funding=True,
    )
