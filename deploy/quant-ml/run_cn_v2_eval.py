"""Run Strategy 1 V2: A-share monthly low-turnover + buffer band + PIT fundamentals."""

from __future__ import annotations

import argparse
import json
import math
import time
from datetime import datetime, timezone
from pathlib import Path

import numpy as np
import pandas as pd

from cn_features import build_cn_cross_sectional_features, load_cn_cache
from cn_v2_monthly import (
    CN_V2_FEATURE_COLS,
    _perf_monthly,
    backtest_cn_buffered_portfolio,
    merge_fina_pit,
    train_predict_cn_v2_monthly,
)


def _index_monthly_bm(idx_df: pd.DataFrame, rebal_dates: list[str], step: int = 20) -> dict:
    ordered = idx_df.sort_values("trade_date").reset_index(drop=True)
    pos_map = {str(d): i for i, d in enumerate(ordered["trade_date"].astype(str))}
    rets = []
    for d in rebal_dates:
        p = pos_map.get(str(d))
        if p is None or p + 1 + step >= len(ordered):
            continue
        o1 = float(ordered.loc[p + 1, "open"])
        o2 = float(ordered.loc[p + 1 + step, "open"])
        if o1 > 0 and o2 > 0:
            rets.append(o2 / o1 - 1.0)
    return _perf_monthly(rets)


def _eval_window(oos: pd.DataFrame, idx300: pd.DataFrame, idx500: pd.DataFrame, trend_map: dict[str, bool], start_date: str | None, label: str) -> dict:
    sub = oos if start_date is None else oos[oos["trade_date"] >= start_date]
    rebal_dates = [str(d) for d in np.sort(sub[sub["fwd_ret"].notna()]["trade_date"].unique())[::20]]

    pfs = {
        "v2_lgbm_top20_nobuf": backtest_cn_buffered_portfolio(oos, "pred_lgbm", top_k=20, buffer_k=20, start_date=start_date),
        "v2_lgbm_top20_buf80": backtest_cn_buffered_portfolio(oos, "pred_lgbm", top_k=20, buffer_k=80, start_date=start_date),
        "v2_lgbm_top30_buf100": backtest_cn_buffered_portfolio(oos, "pred_lgbm", top_k=30, buffer_k=100, start_date=start_date),
        "v2_lgbm_top20_buf80_trend": backtest_cn_buffered_portfolio(oos, "pred_lgbm", top_k=20, buffer_k=80, start_date=start_date, idx_trend_map=trend_map),
        "v2_quality_avoid_q1": backtest_cn_buffered_portfolio(oos, "quality_score", top_k=20, buffer_k=80, start_date=start_date, avoid_q1_col="pred_lgbm"),
    }
    bms = {
        "csi300": _index_monthly_bm(idx300, rebal_dates, 20),
        "csi500": _index_monthly_bm(idx500, rebal_dates, 20),
        "top800_ew": _perf_monthly([float(sub[sub["trade_date"] == d]["fwd_ret"].mean()) for d in rebal_dates]),
    }

    print(f"\n=== {label} ({rebal_dates[0]} -> {rebal_dates[-1]}) ===")
    for name, p in pfs.items():
        s = p["stats"]
        ex300 = s["total_ret_pct"] - bms["csi300"]["total_ret_pct"]
        ex500 = s["total_ret_pct"] - bms["csi500"]["total_ret_pct"]
        print(
            f"  {name:26s} ret={s['total_ret_pct']:+7.2f}%  ann={s['ann_ret_pct']:+6.2f}%  "
            f"DD={s['max_dd_pct']:5.2f}%  Sh={s['sharpe']:+5.2f}  WR={s['win_rate_pct']:4.1f}%  "
            f"MoTO={p['avg_turnover_pct']:4.1f}%  vs300={ex300:+6.2f}%  vs500={ex500:+6.2f}%"
        )
    for bname, bs in bms.items():
        print(
            f"  [BM] {bname:21s} ret={bs['total_ret_pct']:+7.2f}%  ann={bs['ann_ret_pct']:+6.2f}%  "
            f"DD={bs['max_dd_pct']:5.2f}%  Sh={bs['sharpe']:+5.2f}  WR={bs['win_rate_pct']:4.1f}%"
        )
    return {"portfolios": pfs, "benchmarks": bms, "start_date": rebal_dates[0], "end_date": rebal_dates[-1]}


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--cache-dir", required=True)
    parser.add_argument("--out-json", required=True)
    args = parser.parse_args()

    t0 = time.perf_counter()
    root = Path(args.cache_dir)
    panel, basic, idx300, idx500 = load_cn_cache(root)
    fina_path = root / "fina_indicator.csv.gz"
    fina_df = pd.read_csv(fina_path, dtype={"ts_code": str, "ann_date": str, "end_date": str}) if fina_path.exists() else pd.DataFrame()
    print(f"Loaded panel={len(panel):,} rows, fina={len(fina_df):,} rows ({fina_df['ts_code'].nunique() if not fina_df.empty else 0} stocks)")

    feat = build_cn_cross_sectional_features(panel, basic, top_n_liquid=800, min_list_days=60, horizon_days=20)
    feat = merge_fina_pit(feat, fina_df)
    wf = train_predict_cn_v2_monthly(feat, CN_V2_FEATURE_COLS, initial_train_days=240, step_days=60, purge_days=22)
    oos = wf["oos_df"]

    ordered = idx300.sort_values("trade_date").reset_index(drop=True)
    ma60 = ordered["close"].rolling(60, min_periods=20).mean()
    trend_map = {str(d): bool(c >= m) for d, c, m in zip(ordered["trade_date"], ordered["close"], ma60)}

    print(f"\nWalk-Forward 20d Monthly ({len(wf['folds'])} folds, train={wf['train_elapsed_sec']}s)")
    print(f"  LightGBM 20d Rank IC: {json.dumps(wf['ic'])}")
    print("\nTop 12 Factors (including PIT fundamentals):")
    for it in wf["top_features"][:12]:
        print(f"  {it['feature']:22s} {it['gain_pct']:6.2f}%")

    full_res = _eval_window(oos, idx300, idx500, trend_map, None, "Full OOS (Monthly 20d)")
    y1_res = _eval_window(oos, idx300, idx500, trend_map, "20251226", "Recent 1 Year (Monthly 20d)")

    payload = {
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "total_elapsed_sec": round(time.perf_counter() - t0, 2),
        "fina_rows": int(len(fina_df)),
        "ic_20d": wf["ic"],
        "top_features": wf["top_features"][:15],
        "full_oos": full_res,
        "recent_1y": y1_res,
    }
    Path(args.out_json).write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")


if __name__ == "__main__":
    main()
