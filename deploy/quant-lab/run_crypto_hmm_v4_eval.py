"""CLI runner: V4 4-layer ablation (Long -> TwoWay -> +CrossDim -> +SelfLearning) on 3-year data."""

from __future__ import annotations

import json
import os
import sys
import time
from datetime import datetime, timezone
from typing import Any, Dict, List

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from crypto_fetch import (
    align_macro_to_4h_causal,
    fetch_crypto_dataset,
    fetch_yahoo_daily,
)
from markov_hmm_v2 import fit_v2_4h_folds
from markov_hmm_v4 import (
    build_cross_asset_context,
    check_v4_plateau,
    run_v4_4h_walk_forward,
)

DEFAULT_CACHE_DIR = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_30m_cache"
DEFAULT_OUT_JSON = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_hmm_v4_results.json"


def _compound_pct(rets_pct: List[float]) -> float:
    eq = 1.0
    for r in rets_pct:
        eq *= 1.0 + r / 100.0
    return round((eq - 1.0) * 100.0, 2)


def _yearly(res_map: Dict[str, Any]) -> Dict[str, Any]:
    ref = res_map["v4_long_only"]["fold_details"]
    buckets: Dict[str, Dict[str, List[float]]] = {}
    for idx, fd in enumerate(ref):
        yr = datetime.fromtimestamp(fd["end_ms"] / 1000.0, tz=timezone.utc).strftime("%Y")
        slot = buckets.setdefault(yr, {"bh": []})
        slot["bh"].append(fd["buy_hold_pct"])
        for label, d in res_map.items():
            slot.setdefault(label, []).append(d["fold_details"][idx]["return_pct"])
    return {yr: {k: _compound_pct(vs) for k, vs in slot.items()} for yr, slot in sorted(buckets.items())}


def main() -> None:
    t0 = time.time()
    symbols = ["BTCUSDT", "ETHUSDT", "SOLUSDT"]
    bars_by_sym = {
        sym: fetch_crypto_dataset(sym, interval="4h", bars_count=6570, cache_dir=DEFAULT_CACHE_DIR, include_funding=False)
        for sym in symbols
    }

    print("=== Fetching 3y daily macro data (SPY / ^VIX / DX-Y.NYB) ===")
    macro_raw: Dict[str, List[Dict[str, Any]]] = {}
    for m_sym in ("SPY", "^VIX", "DX-Y.NYB"):
        macro_raw[m_sym] = fetch_yahoo_daily(m_sym, range_str="3y", cache_dir=DEFAULT_CACHE_DIR)
        print(f"  {m_sym}: {len(macro_raw[m_sym])} daily rows")

    report: Dict[str, Any] = {
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
        "fees_bps": {"long_per_side": 10.0, "short_per_side": 12.0},
        "macro_rows": {k: len(v) for k, v in macro_raw.items()},
        "symbols": {},
    }

    modes = (
        "v4_long_only",
        "v4_long_selflearn_shadow",
        "v4_twoway",
        "v4_twoway_cross",
        "v4_twoway_cross_selflearn",
        "v4_twoway_cross_selflearn_shadow",
    )

    for sym in symbols:
        bars = bars_by_sym[sym]
        macro_aligned = {m_sym: align_macro_to_4h_causal(bars, rows) for m_sym, rows in macro_raw.items()}
        ctx = build_cross_asset_context(sym, bars_by_sym, macro_aligned)
        prefit = fit_v2_4h_folds(bars, train_bars_4h=360, test_bars_4h=180, em_max_iter=30)

        res_map: Dict[str, Any] = {}
        print(f"\n=== {sym} (3-Year 4H, 35 rolling 30d OOS folds) ===")
        for mode in modes:
            m = run_v4_4h_walk_forward(sym, bars, ctx, mode=mode, prefit_folds=prefit)
            slim = {k: v for k, v in m.items() if k != "trades_log"}
            res_map[mode] = slim
            ls = slim["long_stats"]
            ss = slim["short_stats"]
            print(
                f"  [{mode:32s}] wr={slim['win_rate_pct']:5.1f}% pf={slim['profit_factor']:4.2f} "
                f"avgW={slim['avg_win_pct']:+5.2f}% avgL={slim['avg_loss_pct']:+6.2f}% pay={slim['payoff_ratio']:4.2f} "
                f"ret={slim['total_return_pct']:+7.2f}% (BH {slim['buy_hold_pct']:+6.2f}%) "
                f"dd={slim['max_drawdown_pct']:5.2f}% n={slim['trades']:3d} "
                f"| L:{ls['trades']:3d}({ls['win_rate_pct']:4.1f}%) S:{ss['trades']:3d}({ss['win_rate_pct']:4.1f}%)"
            )

        yr = _yearly(res_map)
        for y, yv in yr.items():
            print(
                f"    year[{y}]: BH={yv['bh']:+7.2f}% | long={yv['v4_long_only']:+7.2f}% | "
                f"long+sh={yv['v4_long_selflearn_shadow']:+7.2f}% | 2way+L={yv['v4_twoway_cross_selflearn']:+7.2f}% | "
                f"2way+sh={yv['v4_twoway_cross_selflearn_shadow']:+7.2f}%"
            )

        for snap_mode in ("v4_long_selflearn_shadow", "v4_twoway_cross_selflearn_shadow"):
            snap = res_map[snap_mode]["learner_snapshot"]
            if snap:
                print(
                    f"    snapshot[{snap_mode}]:",
                    {
                        k: f"w={v['weight']} wr={v['ewma_wr_pct']}% n={v['trades']} sh={v['shadow_trades']} p={v['pause_count']}/u={v['unpause_count']} now={v['paused']}"
                        for k, v in snap.items()
                    },
                )

        plateau = check_v4_plateau(sym, bars, ctx, prefit_folds=prefit, mode="v4_long_selflearn_shadow")
        print(
            f"  [plateau long+sh] pass={plateau['plateau_passed']} pos={plateau['positive_ratio']*100:.0f}% "
            f"wr=[{plateau['min_wr_pct']:.1f}%, {plateau['max_wr_pct']:.1f}%] "
            f"ret=[{plateau['min_return_pct']:+.2f}%, {plateau['max_return_pct']:+.2f}%]"
        )

        report["symbols"][sym] = {
            "results": res_map,
            "yearly": yr,
            "plateau": plateau,
        }

    report["elapsed_sec"] = round(time.time() - t0, 2)
    os.makedirs(os.path.dirname(DEFAULT_OUT_JSON), exist_ok=True)
    with open(DEFAULT_OUT_JSON, "w", encoding="utf-8") as fh:
        json.dump(report, fh, ensure_ascii=False, indent=2)
    print(f"\n=== Done in {report['elapsed_sec']}s -> {DEFAULT_OUT_JSON} ===")


if __name__ == "__main__":
    main()
