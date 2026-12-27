"""Run full 3-year A-share cross-sectional LightGBM ranking evaluation."""

from __future__ import annotations

import argparse
import json
import time
from datetime import datetime, timezone
from pathlib import Path

import numpy as np

from cn_features import CN_FEATURE_COLS, build_cn_cross_sectional_features, load_cn_cache
from cn_lgbm_pipeline import (
    backtest_cn_weekly_portfolio,
    compute_index_weekly_benchmark,
    compute_universe_ew_benchmark,
    predict_regression_compact_json,
    train_predict_cn_walk_forward,
)
from model_pipeline import export_booster_to_compact_json


def _build_csi300_trend_map(idx300_df) -> dict[str, bool]:
    if idx300_df.empty:
        return {}
    ordered = idx300_df.sort_values("trade_date").reset_index(drop=True)
    ma60 = ordered["close"].rolling(60, min_periods=20).mean()
    return {str(d): bool(c >= m) for d, c, m in zip(ordered["trade_date"], ordered["close"], ma60)}


def _eval_window(oos_df, idx300, idx500, trend_map, start_date: str | None, label: str) -> dict:
    sub = oos_df if start_date is None else oos_df[oos_df["trade_date"] >= start_date]
    sub_dates = np.sort(sub[sub["fwd_ret"].notna()]["trade_date"].unique())
    rebal_dates = [str(d) for d in sub_dates[::5]]

    portfolios = {
        "lgbm_top20": backtest_cn_weekly_portfolio(oos_df, "pred_lgbm", top_k=20, start_date=start_date),
        "lgbm_top30": backtest_cn_weekly_portfolio(oos_df, "pred_lgbm", top_k=30, start_date=start_date),
        "lgbm_top20_csi300_guard": backtest_cn_weekly_portfolio(
            oos_df, "pred_lgbm", top_k=20, start_date=start_date, idx_trend_map=trend_map
        ),
        "ridge_top20": backtest_cn_weekly_portfolio(oos_df, "pred_ridge", top_k=20, start_date=start_date),
    }
    bms = {
        "csi300": compute_index_weekly_benchmark(idx300, rebal_dates),
        "csi500": compute_index_weekly_benchmark(idx500, rebal_dates),
        "top800_ew": compute_universe_ew_benchmark(oos_df, start_date=start_date),
    }

    print(f"\n=== {label} ({rebal_dates[0]} -> {rebal_dates[-1]}) ===")
    for name, p in portfolios.items():
        s = p["stats"]
        ex300 = s["total_ret_pct"] - bms["csi300"]["total_ret_pct"]
        ex500 = s["total_ret_pct"] - bms["csi500"]["total_ret_pct"]
        print(
            f"  {name:24s} ret={s['total_ret_pct']:+7.2f}%  ann={s['ann_ret_pct']:+6.2f}%  "
            f"DD={s['max_dd_pct']:5.2f}%  Sh={s['sharpe']:+5.2f}  WR={s['win_rate_pct']:4.1f}%  "
            f"TO={p['avg_turnover_pct']:4.1f}%  vs300={ex300:+6.2f}%  vs500={ex500:+6.2f}%"
        )
    for bname, bs in bms.items():
        print(
            f"  [BM] {bname:19s} ret={bs['total_ret_pct']:+7.2f}%  ann={bs['ann_ret_pct']:+6.2f}%  "
            f"DD={bs['max_dd_pct']:5.2f}%  Sh={bs['sharpe']:+5.2f}  WR={bs['win_rate_pct']:4.1f}%"
        )
    return {"portfolios": portfolios, "benchmarks": bms, "start_date": rebal_dates[0], "end_date": rebal_dates[-1]}


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--cache-dir", required=True)
    parser.add_argument("--out-json", required=True)
    parser.add_argument("--export-model", required=True)
    args = parser.parse_args()

    t0 = time.perf_counter()
    panel, basic, idx300, idx500 = load_cn_cache(args.cache_dir)
    print(f"Loaded panel: {len(panel):,} rows, {panel['trade_date'].nunique()} days, {panel['ts_code'].nunique()} stocks")

    t_feat = time.perf_counter()
    feat_df = build_cn_cross_sectional_features(panel, basic, top_n_liquid=800, min_list_days=60, horizon_days=5)
    feat_sec = time.perf_counter() - t_feat
    print(f"Built investable Top-800 features: {len(feat_df):,} rows in {feat_sec:.2f}s")

    wf = train_predict_cn_walk_forward(feat_df, CN_FEATURE_COLS, initial_train_days=240, step_days=60, purge_days=7)
    oos = wf["oos_df"]
    trend_map = _build_csi300_trend_map(idx300)

    print(
        f"\nWalk-Forward ({len(wf['folds'])} folds, train={wf['train_elapsed_sec']}s)\n"
        f"  LightGBM Rank IC: {json.dumps(wf['lgbm_ic'])}\n"
        f"  Ridge    Rank IC: {json.dumps(wf['ridge_ic'])}"
    )
    print("\n5-Quintile Monotonicity (LightGBM, weekly T+1 open):")
    for q in wf["lgbm_quintiles"]:
        print(
            f"  {q['quintile']}: cum={q['cum_ret_pct']:+7.2f}%  ann={q['ann_ret_pct']:+6.2f}%  "
            f"avg_5d={q['avg_5d_ret_pct']:+6.3f}%  n={q['periods']}"
        )
    print("\nTop 12 A-Share Factors:")
    for it in wf["top_features"][:12]:
        print(f"  {it['feature']:22s} {it['gain_pct']:6.2f}%")

    full_res = _eval_window(oos, idx300, idx500, trend_map, None, "Full OOS")
    y1_res = _eval_window(oos, idx300, idx500, trend_map, "20251226", "Recent 1 Year")

    booster = wf["last_booster"]
    compact = export_booster_to_compact_json(booster, CN_FEATURE_COLS)
    compact["format"] = "intelhub_lgbm_regression_v1"
    exp_path = Path(args.export_model)
    exp_path.parent.mkdir(parents=True, exist_ok=True)
    exp_path.write_text(json.dumps(compact, ensure_ascii=False, separators=(",", ":")), encoding="utf-8")
    size_kb = round(exp_path.stat().st_size / 1024.0, 1)

    sample = oos[CN_FEATURE_COLS].tail(200).to_numpy(dtype=np.float32)
    diff = float(np.max(np.abs(booster.predict(sample) - np.array([predict_regression_compact_json(compact, r.tolist()) for r in sample]))))
    print(f"\nJSON Export: {size_kb} KB, {compact['num_trees']} trees, max_diff={diff:.2e}")

    payload = {
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "total_elapsed_sec": round(time.perf_counter() - t0, 2),
        "feature_elapsed_sec": round(feat_sec, 2),
        "train_elapsed_sec": wf["train_elapsed_sec"],
        "panel_rows": int(len(panel)),
        "panel_days": int(panel["trade_date"].nunique()),
        "panel_stocks": int(panel["ts_code"].nunique()),
        "investable_rows": int(len(feat_df)),
        "folds_count": len(wf["folds"]),
        "lgbm_ic": wf["lgbm_ic"],
        "ridge_ic": wf["ridge_ic"],
        "lgbm_quintiles": wf["lgbm_quintiles"],
        "top_features": wf["top_features"][:15],
        "full_oos": full_res,
        "recent_1y": y1_res,
        "export_verification": {
            "model_size_kb": size_kb,
            "num_trees": compact["num_trees"],
            "max_abs_diff": diff,
        },
    }
    Path(args.out_json).write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")


if __name__ == "__main__":
    main()
