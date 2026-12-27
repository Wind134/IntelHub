"""Unified 1-year (2025-12-27 -> 2026-12-27) & 3-year comparison across V2/V3/V4/V5."""

from __future__ import annotations

import json
import os
import sys
import time
from datetime import datetime, timezone
from typing import Any, Dict

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from crypto_fetch import fetch_crypto_dataset, fetch_crypto_fng
from markov_hmm_v2 import fit_v2_4h_folds, run_v2_4h_walk_forward
from markov_hmm_v3 import run_v3_4h_walk_forward
from markov_hmm_v4 import build_cross_asset_context, run_v4_4h_walk_forward
from markov_hmm_v5 import run_v5_1y_eval

CACHE_DIR = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_30m_cache"
SIGNALS_JSON = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\intel_real_signals.json"
OUT_JSON = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_1y_v5_results.json"


def _slim(d: Dict[str, Any]) -> Dict[str, Any]:
    return {k: v for k, v in d.items() if k not in ("trades_log", "fold_details")}


def main() -> None:
    t0 = time.time()
    fng_rows = fetch_crypto_fng(limit=1200, cache_dir=CACHE_DIR)
    print(f"Loaded {len(fng_rows)} daily Crypto Fear & Greed rows (latest={fng_rows[-1]['value']} {fng_rows[-1]['label']})")

    with open(SIGNALS_JSON, "r", encoding="utf-8") as fh:
        raw_events = json.load(fh)["events"]

    symbols = ["BTCUSDT", "ETHUSDT", "SOLUSDT"]
    bars_by_sym = {
        sym: fetch_crypto_dataset(sym, interval="4h", bars_count=6570, cache_dir=CACHE_DIR, include_funding=False)
        for sym in symbols
    }

    start_1y_ms = int(datetime(2025, 12, 27, 0, 0, tzinfo=timezone.utc).timestamp() * 1000)
    start_3y_ms = int(bars_by_sym["BTCUSDT"][360]["open_time_ms"])

    report: Dict[str, Any] = {
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
        "fng_rows": len(fng_rows),
        "fng_latest": fng_rows[-1],
        "part_a_1y": {},
        "part_b_3y": {},
    }

    print("\n========== PART A: Last 1 Year (2025-12-27 -> 2026-12-26) ==========")
    for sym in symbols:
        bars = bars_by_sym[sym]
        prefit_all = fit_v2_4h_folds(bars, train_bars_4h=360, test_bars_4h=180, em_max_iter=30)
        prefit_1y = [
            (fs, fe, sc, hm)
            for (fs, fe, sc, hm) in prefit_all
            if int(bars[fe - 1]["close_time_ms"]) > start_1y_ms
        ]
        ctx = build_cross_asset_context(sym, bars_by_sym)

        v2 = run_v2_4h_walk_forward(bars, mode="v2_hmm_4h", prefit_folds=prefit_1y)
        v3 = run_v3_4h_walk_forward(bars, mode="v3_hmm_rev", prefit_folds=prefit_1y)
        v4_long = run_v4_4h_walk_forward(sym, bars, ctx, mode="v4_long_only", prefit_folds=prefit_1y)
        v4_sh = run_v4_4h_walk_forward(sym, bars, ctx, mode="v4_long_selflearn_shadow", prefit_folds=prefit_1y)
        v5_fng = run_v5_1y_eval(bars, sym, fng_rows, raw_events, start_1y_ms, mode="v5_fng_guard", prefit_folds=prefit_all)
        v5_coin = run_v5_1y_eval(bars, sym, fng_rows, raw_events, start_1y_ms, mode="v5_fng_plus_coin_news", prefit_folds=prefit_all)
        v5_snip = run_v5_1y_eval(bars, sym, fng_rows, raw_events, start_1y_ms, mode="v5_sniper_fng", prefit_folds=prefit_all)

        rows = {
            "v2_hmm_4h": {
                "win_rate_pct": v2.win_rate_pct, "profit_factor": v2.profit_factor,
                "total_return_pct": v2.total_return_pct, "buy_hold_pct": v2.buy_hold_pct,
                "max_drawdown_pct": v2.max_drawdown_pct, "trades": v2.trades,
            },
            "v3_hmm_rev": {
                "win_rate_pct": v3.win_rate_pct, "profit_factor": v3.profit_factor,
                "avg_win_pct": v3.avg_win_pct, "avg_loss_pct": v3.avg_loss_pct,
                "total_return_pct": v3.total_return_pct, "buy_hold_pct": v3.buy_hold_pct,
                "max_drawdown_pct": v3.max_drawdown_pct, "trades": v3.trades,
            },
            "v4_long_only": _slim(v4_long),
            "v4_long_selflearn_shadow": _slim(v4_sh),
            "v5_fng_guard": _slim(v5_fng),
            "v5_fng_plus_coin_news": _slim(v5_coin),
            "v5_sniper_fng": _slim(v5_snip),
        }
        print(f"\n--- {sym} (1Y BH={v5_fng['buy_hold_pct']:+.2f}%) ---")
        for name, d in rows.items():
            extra = f" blkF={d.get('blocked_fng', 0)} blkN={d.get('blocked_news', 0)}" if name.startswith("v5_") else ""
            print(
                f"  [{name:24s}] wr={d['win_rate_pct']:5.1f}% pf={d['profit_factor']:4.2f} "
                f"ret={d['total_return_pct']:+7.2f}% dd={d['max_drawdown_pct']:5.2f}% n={d['trades']:3d}{extra}"
            )
        report["part_a_1y"][sym] = rows

    print("\n========== PART B: 3-Year Sanity Check (2024-2026) ==========")
    for sym in symbols:
        bars = bars_by_sym[sym]
        prefit_all = fit_v2_4h_folds(bars, train_bars_4h=360, test_bars_4h=180, em_max_iter=30)
        s_ms = int(bars[prefit_all[0][0]]["open_time_ms"])
        v4_3y = _slim(run_v5_1y_eval(bars, sym, fng_rows, raw_events, s_ms, mode="v4_long_only", prefit_folds=prefit_all))
        v5f_3y = _slim(run_v5_1y_eval(bars, sym, fng_rows, raw_events, s_ms, mode="v5_fng_guard", prefit_folds=prefit_all))
        v5s_3y = _slim(run_v5_1y_eval(bars, sym, fng_rows, raw_events, s_ms, mode="v5_sniper_fng", prefit_folds=prefit_all))

        print(f"--- {sym} (3Y BH={v4_3y['buy_hold_pct']:+.2f}%) ---")
        for name, d in (("v4_long_only", v4_3y), ("v5_fng_guard", v5f_3y), ("v5_sniper_fng", v5s_3y)):
            print(
                f"  [{name:16s}] wr={d['win_rate_pct']:5.1f}% pf={d['profit_factor']:4.2f} "
                f"avgW={d['avg_win_pct']:+5.2f}% avgL={d['avg_loss_pct']:+6.2f}% "
                f"ret={d['total_return_pct']:+7.2f}% dd={d['max_drawdown_pct']:5.2f}% n={d['trades']:3d} blkF={d['blocked_fng']}"
            )
        report["part_b_3y"][sym] = {
            "v4_long_only": v4_3y,
            "v5_fng_guard": v5f_3y,
            "v5_sniper_fng": v5s_3y,
        }

    report["elapsed_sec"] = round(time.time() - t0, 2)
    with open(OUT_JSON, "w", encoding="utf-8") as fh:
        json.dump(report, fh, ensure_ascii=False, indent=2)
    print(f"\n=== Done in {report['elapsed_sec']}s -> {OUT_JSON} ===")


if __name__ == "__main__":
    main()
