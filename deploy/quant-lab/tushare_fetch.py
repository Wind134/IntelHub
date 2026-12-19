"""Pure-stdlib Tushare Pro historical daily OHLCV + adj_factor downloader for quant-lab."""

from __future__ import annotations

import argparse
import csv
from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Tuple
from urllib import request

try:
    from zoneinfo import ZoneInfo
except ImportError:  # pragma: no cover
    ZoneInfo = None  # type: ignore

from backtest import check_parameter_plateau, run_walk_forward
from pit_adjust import pit_forward_adjust
from storage import CorpAction, ResearchStore, validate_data_gate


def _load_tz(name: str, fallback_hours: int):
    if ZoneInfo is not None:
        try:
            return ZoneInfo(name)
        except Exception:
            pass
    return timezone(timedelta(hours=fallback_hours))


_TZ_CN = _load_tz("Asia/Shanghai", 8)
_TZ_HK = _load_tz("Asia/Hong_Kong", 8)
_TZ_US = _load_tz("America/New_York", -5)

TushareFetcher = Callable[[str, str, Dict[str, Any], str], List[Dict[str, Any]]]


def fetch_tushare_api(
    token: str,
    api_name: str,
    params: Dict[str, Any],
    fields: str = "",
    endpoint: str = "https://api.tushare.pro",
    timeout: float = 15.0,
) -> List[Dict[str, Any]]:  # pragma: no cover
    """Calls Tushare Pro HTTP API and converts fields/items into a list of dicts."""
    tok = token.strip()
    if not tok:
        raise ValueError("TUSHARE_TOKEN is required")
    body: Dict[str, Any] = {"api_name": api_name, "token": tok, "params": params}
    if fields:
        body["fields"] = fields
    req = request.Request(
        endpoint,
        data=json.dumps(body).encode("utf-8"),
        method="POST",
        headers={"Content-Type": "application/json"},
    )
    with request.urlopen(req, timeout=timeout) as resp:
        payload = json.loads(resp.read().decode("utf-8"))
    code = int(payload.get("code", -1) or 0)
    if code != 0:
        raise RuntimeError(f"tushare {api_name} failed code={code} msg={payload.get('msg')}")
    data = payload.get("data") or {}
    cols = [str(c) for c in (data.get("fields") or [])]
    items = data.get("items") or []
    return [dict(zip(cols, row)) for row in items]


def canonical_to_tushare(symbol: str) -> Tuple[str, str, str]:
    """Converts symbol to `(canonical_symbol, market, ts_code)`."""
    raw = symbol.strip().upper()
    if ":" in raw:
        prefix, body = raw.split(":", 1)
    else:
        body = raw
        if body.endswith((".SH", ".SZ", ".BJ")):
            prefix = "CN"
        elif body.endswith(".HK"):
            prefix = "HK"
        elif body.endswith(".US"):
            prefix = "US"
        elif body.isdigit() and len(body) == 6:
            prefix = "CN"
            body = f"{body}.{'SH' if body.startswith(('5', '6', '9')) else 'SZ'}"
        else:
            prefix = "US"
            body = f"{body}.US"

    if prefix == "US":
        ticker = body[:-3] if body.endswith(".US") else body
        return f"US:{ticker}.US", "US", ticker
    if prefix == "HK":
        code = body if body.endswith(".HK") else f"{body}.HK"
        return f"HK:{code}", "HK", code
    code = body
    if "." not in code:
        code = f"{code}.{'SH' if code.startswith(('5', '6', '9')) else 'SZ'}"
    return f"CN:{code}", "CN", code


def _trade_date_close_ms(trade_date: str, market: str) -> int:
    clean = str(trade_date).replace("-", "").strip()[:8]
    dt = datetime.strptime(clean, "%Y%m%d")
    if market == "CN":
        local = dt.replace(hour=15, minute=0, tzinfo=_TZ_CN)
    elif market == "HK":
        local = dt.replace(hour=16, minute=0, tzinfo=_TZ_HK)
    else:
        local = dt.replace(hour=16, minute=0, tzinfo=_TZ_US)
    return int(local.timestamp() * 1000)


def parse_tushare_daily_rows(canon_sym: str, market: str, rows: List[Dict[str, Any]]) -> List[Dict[str, Any]]:
    """Converts raw Tushare daily/fund_daily/hk_daily/us_daily dicts into unadjusted 1d bars."""
    out: List[Dict[str, Any]] = []
    vol_mult = 100.0 if market == "CN" else 1.0  # Tushare CN daily/fund_daily vol is in lots (手)
    for r in rows:
        td = str(r.get("trade_date", "")).replace("-", "").strip()[:8]
        if len(td) != 8:
            continue
        o = float(r.get("open") or 0.0)
        h = float(r.get("high") or 0.0)
        l = float(r.get("low") or 0.0)
        c = float(r.get("close") or 0.0)
        if o <= 0 or h <= 0 or l <= 0 or c <= 0:
            continue
        vol = max(0.0, float(r.get("vol") or 0.0) * vol_mult)
        out.append(
            {
                "symbol": canon_sym,
                "timeframe": "1d",
                "trade_date": td,
                "close_time_ms": _trade_date_close_ms(td, market),
                "open": o,
                "high": max(h, o, c),
                "low": min(l, o, c),
                "close": c,
                "volume": vol,
                "adjusted": False,
                "source": "tushare",
            }
        )
    out.sort(key=lambda x: x["close_time_ms"])
    return out


def derive_corp_actions_from_adj_factor(
    canon_sym: str,
    adj_rows: List[Dict[str, Any]],
    bar_ts_by_date: Dict[str, int],
) -> List[CorpAction]:
    """Derives step-change CorpAction entries from Tushare adj_factor so PIT qfq matches exactly."""
    ordered = sorted(
        (
            (str(r.get("trade_date", "")).replace("-", "").strip()[:8], float(r.get("adj_factor") or 0.0))
            for r in adj_rows
            if r.get("trade_date") and float(r.get("adj_factor") or 0.0) > 0
        ),
        key=lambda x: x[0],
    )
    actions: List[CorpAction] = []
    prev_factor: Optional[float] = None
    for td, fac in ordered:
        if prev_factor is not None and abs(fac / prev_factor - 1.0) > 1e-6:
            ex_ms = bar_ts_by_date.get(td)
            if ex_ms is not None:
                actions.append(
                    CorpAction(
                        symbol=canon_sym,
                        ex_time_ms=ex_ms,
                        split_ratio=fac / prev_factor,
                        cash_div=0.0,
                        source="tushare_adj_factor",
                    )
                )
        prev_factor = fac
    return actions


def download_symbol_to_store(
    store: ResearchStore,
    token: str,
    symbol: str,
    start_date: str,
    end_date: str,
    fetcher: TushareFetcher = fetch_tushare_api,
) -> Dict[str, Any]:
    """Downloads raw unadjusted daily bars + adj_factor-derived corp_actions into ResearchStore."""
    canon_sym, market, ts_code = canonical_to_tushare(symbol)
    params = {"ts_code": ts_code, "start_date": start_date, "end_date": end_date}

    api_used = "daily"
    if market == "CN":
        rows = fetcher(token, "daily", params, "ts_code,trade_date,open,high,low,close,vol,amount")
        if not rows:
            api_used = "fund_daily"
            rows = fetcher(token, "fund_daily", params, "ts_code,trade_date,open,high,low,close,vol,amount")
    elif market == "HK":
        api_used = "hk_daily"
        rows = fetcher(token, "hk_daily", params, "ts_code,trade_date,open,high,low,close,vol,amount")
    else:
        api_used = "us_daily"
        rows = fetcher(token, "us_daily", params, "ts_code,trade_date,open,high,low,close,vol,amount")

    bars = parse_tushare_daily_rows(canon_sym, market, rows)
    bar_ts_by_date = {str(b["trade_date"]): int(b["close_time_ms"]) for b in bars}
    inserted_bars = store.insert_raw_bars(bars)

    actions: List[CorpAction] = []
    if market == "CN" and bars:
        adj_rows = fetcher(token, "adj_factor", params, "ts_code,trade_date,adj_factor")
        actions = derive_corp_actions_from_adj_factor(canon_sym, adj_rows, bar_ts_by_date)
    elif market == "HK" and bars:
        try:
            adj_rows = fetcher(token, "hk_daily_adj", params, "ts_code,trade_date,adj_factor")
            actions = derive_corp_actions_from_adj_factor(canon_sym, adj_rows, bar_ts_by_date)
        except Exception:
            actions = []

    inserted_actions = store.insert_corp_actions(actions) if actions else 0
    return {
        "symbol": canon_sym,
        "market": market,
        "api": api_used,
        "bars": inserted_bars,
        "corp_actions": inserted_actions,
    }


def export_bars_csv(bars: List[Dict[str, Any]], csv_path: str) -> None:
    """Exports raw or PIT-adjusted OHLCV bars to standard CSV for external research tools."""
    target = Path(csv_path)
    target.parent.mkdir(parents=True, exist_ok=True)
    fields = ["symbol", "timeframe", "close_time_ms", "open", "high", "low", "close", "volume", "adjusted", "source"]
    with target.open("w", encoding="utf-8", newline="") as fh:
        writer = csv.DictWriter(fh, fieldnames=fields, extrasaction="ignore")
        writer.writeheader()
        for b in bars:
            writer.writerow(b)


def main(argv: Optional[List[str]] = None) -> int:  # pragma: no cover
    today = datetime.now(timezone.utc)
    default_end = today.strftime("%Y%m%d")
    default_start = (today - timedelta(days=730)).strftime("%Y%m%d")

    parser = argparse.ArgumentParser(description="Download Tushare Pro daily OHLCV + adj_factor into quant-lab store")
    parser.add_argument("--symbols", required=True, help="Comma-separated symbols, e.g. CN:600519.SH,CN:510300.SH")
    parser.add_argument("--start", default=default_start, help="Start date YYYYMMDD (default: 2 years ago)")
    parser.add_argument("--end", default=default_end, help="End date YYYYMMDD (default: today)")
    parser.add_argument("--db", default="quant_research.db", help="DuckDB/SQLite path")
    parser.add_argument("--token", default=os.getenv("TUSHARE_TOKEN", ""), help="Tushare Pro token (or $TUSHARE_TOKEN)")
    parser.add_argument("--csv-dir", default="", help="Optional directory to export raw & PIT-adjusted CSV files")
    parser.add_argument("--run-backtest", action="store_true", help="Run Data Gate + Walk-Forward + Plateau validation")
    args = parser.parse_args(argv)

    token = args.token.strip()
    if not token:
        parser.error("Missing Tushare Pro token: pass --token or set TUSHARE_TOKEN")

    symbols = [s.strip() for s in args.symbols.split(",") if s.strip()]
    store = ResearchStore(args.db)
    summary: List[Dict[str, Any]] = []
    try:
        for sym in symbols:
            info = download_symbol_to_store(store, token, sym, args.start, args.end)
            canon = str(info["symbol"])
            raw_bars = store.load_bars(canon, "1d")
            actions = store.load_corp_actions(canon)
            if args.csv_dir and raw_bars:
                safe = canon.replace(":", "_").replace("/", "_")
                export_bars_csv(raw_bars, os.path.join(args.csv_dir, f"{safe}_raw_1d.csv"))
                pit_bars = pit_forward_adjust(raw_bars, actions, as_of_ms=int(raw_bars[-1]["close_time_ms"]))
                export_bars_csv(pit_bars, os.path.join(args.csv_dir, f"{safe}_pit_qfq_1d.csv"))
            if args.run_backtest and raw_bars:
                require_ca = info["market"] == "CN"
                validate_data_gate(raw_bars, corp_actions=actions, require_corp_actions_for_equity=require_ca)
                pit_bars = pit_forward_adjust(raw_bars, actions, as_of_ms=int(raw_bars[-1]["close_time_ms"]))
                wf = run_walk_forward(pit_bars)
                plat = check_parameter_plateau(pit_bars)
                info["walk_forward"] = {
                    "folds": wf.folds,
                    "mean_oos_return_pct": wf.mean_oos_return_pct,
                    "worst_drawdown_pct": wf.worst_drawdown_pct,
                    "passed": wf.passed,
                }
                info["plateau"] = plat
            summary.append(info)
    finally:
        store.close()
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":  # pragma: no cover
    raise SystemExit(main())
