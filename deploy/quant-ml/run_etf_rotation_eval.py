"""Run full 6Y cross-asset ETF rotation benchmark & 9-cell parameter plateau check."""

from __future__ import annotations

import argparse
import json
from datetime import datetime, timezone
from pathlib import Path

from etf_rotation import (
    compute_etf_benchmarks,
    load_etf_panel,
    run_etf_lgbm_walk_forward,
    run_etf_plateau,
    run_etf_strategy,
)


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--etf-csv", required=True)
    parser.add_argument("--out-json", required=True)
    args = parser.parse_args()

    df = load_etf_panel(args.etf_csv)
    print(f"Loaded ETF panel: {len(df):,} rows, {df['ts_code'].nunique()} ETFs, {df['trade_date'].min()} -> {df['trade_date'].max()}")

    strats = {}
    for name in ("etf_dual_mom_top2", "etf_dual_mom_top3", "etf_risk_parity_trend"):
        strats[name] = run_etf_strategy(df, strategy=name)
    lgb_wf = run_etf_lgbm_walk_forward(df)

    base_start = strats["etf_dual_mom_top2"]["first_date"]
    bms = compute_etf_benchmarks(df, start_date=base_start)
    plateau = run_etf_plateau(df)

    print(f"\n=== Cross-Asset ETF Rotation ({base_start} -> {strats['etf_dual_mom_top2']['last_date']}) ===")
    print("  Strategy                 | Full Ret / Ann / DD / Sharpe |  2Y Ret / DD  |  1Y Ret / DD  | AnnTO")
    for name, r in strats.items():
        f, y2, y1 = r["full"], r["recent_2y"], r["recent_1y"]
        print(
            f"  {name:24s} | {f['total_ret_pct']:+6.1f}% / {f['ann_ret_pct']:+5.1f}% / {f['max_dd_pct']:4.1f}% / {f['sharpe']:+4.2f} "
            f"| {y2['total_ret_pct']:+6.1f}% / {y2['max_dd_pct']:4.1f}% | {y1['total_ret_pct']:+6.1f}% / {y1['max_dd_pct']:4.1f}% | {r['avg_ann_turnover_pct']:4.0f}%"
        )
    f, y2, y1 = lgb_wf["full"], lgb_wf["recent_2y"], lgb_wf["recent_1y"]
    print(
        f"  {'etf_lgbm_wf (OOS)':24s} | {f['total_ret_pct']:+6.1f}% / {f['ann_ret_pct']:+5.1f}% / {f['max_dd_pct']:4.1f}% / {f['sharpe']:+4.2f} "
        f"| {y2['total_ret_pct']:+6.1f}% / {y2['max_dd_pct']:4.1f}% | {y1['total_ret_pct']:+6.1f}% / {y1['max_dd_pct']:4.1f}% |   -"
    )
    print("  --- Benchmarks ---")
    for bname, b in bms.items():
        f, y2, y1 = b["full"], b["recent_2y"], b["recent_1y"]
        print(
            f"  [BM] {bname:19s} | {f['total_ret_pct']:+6.1f}% / {f['ann_ret_pct']:+5.1f}% / {f['max_dd_pct']:4.1f}% / {f['sharpe']:+4.2f} "
            f"| {y2['total_ret_pct']:+6.1f}% / {y2['max_dd_pct']:4.1f}% | {y1['total_ret_pct']:+6.1f}% / {y1['max_dd_pct']:4.1f}% |"
        )

    print("\n=== Parameter Plateau (etf_dual_mom_top2, 3x3 = 9 cells) ===")
    for p in plateau:
        print(
            f"  lb={p['lookback']:5s} rb={p['rebal_days']:2d}d -> "
            f"Full Ann={p['full_ann_pct']:+5.2f}% DD={p['full_dd_pct']:4.1f}% Sharpe={p['full_sharpe']:+4.2f} | "
            f"2Y={p['recent_2y_ret_pct']:+5.1f}% | 1Y={p['recent_1y_ret_pct']:+5.1f}%"
        )

    print(f"\n=== Latest Allocation ({strats['etf_dual_mom_top2']['last_date']}) ===")
    for name in ("etf_dual_mom_top2", "etf_risk_parity_trend"):
        print(f"  {name}: {strats[name]['latest_weights']}")

    # Strip heavy arrays before saving JSON
    compact_strats = {
        k: {kk: vv for kk, vv in v.items() if kk not in ("dates", "equity")}
        for k, v in strats.items()
    }
    payload = {
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "strategies": compact_strats,
        "lgbm_wf": lgb_wf,
        "benchmarks": bms,
        "plateau": plateau,
    }
    Path(args.out_json).write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")


if __name__ == "__main__":
    main()
