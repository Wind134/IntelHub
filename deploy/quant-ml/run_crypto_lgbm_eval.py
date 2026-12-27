"""Run full purged walk-forward LightGBM benchmark on cached 4H crypto + FNG + macro data."""

from __future__ import annotations

import argparse
import json
import time
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Dict

import numpy as np

from backtest import backtest_coin_oos
from features import COINS, FEATURE_COLS, build_crypto_4h_features, load_cached_data
from model_pipeline import (
    export_booster_to_compact_json,
    predict_compact_json,
    train_predict_purged_walk_forward,
)


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--cache-dir", required=True)
    parser.add_argument("--out-json", required=True)
    parser.add_argument("--export-model", required=True)
    parser.add_argument("--v5-baseline", default="")
    args = parser.parse_args()

    t_start = time.perf_counter()
    bars_by_sym, fng_rows, macro_by_name = load_cached_data(args.cache_dir)
    df = build_crypto_4h_features(bars_by_sym, fng_rows, macro_by_name, warmup=60, horizon=18)

    wf = train_predict_purged_walk_forward(
        df,
        FEATURE_COLS,
        train_bars=1800,
        test_bars=360,
        purge_bars=19,
        seed=42,
        n_estimators=160,
    )
    df["pred_prob"] = wf["oos_probs"]

    # Determine OOS start and 1Y window start (2025-12-27 00:00 UTC)
    oos_df = df[df["pred_prob"].notna()]
    oos_start_ms = int(oos_df["open_time_ms"].min())
    oos_end_ms = int(oos_df["open_time_ms"].max())
    one_y_start_ms = int(datetime(2025, 12, 27, 0, 0, tzinfo=timezone.utc).timestamp() * 1000)

    results_1y: Dict[str, Dict[str, Any]] = {}
    results_oos: Dict[str, Dict[str, Any]] = {}
    for sym in COINS:
        cdf = df[df["symbol"] == sym]
        results_1y[sym] = {}
        results_oos[sym] = {}
        for mode in ("lgbm_pure", "lgbm_fng_guard", "lgbm_sniper"):
            results_1y[sym][mode] = backtest_coin_oos(cdf, mode=mode, eval_start_ms=one_y_start_ms)
            results_oos[sym][mode] = backtest_coin_oos(cdf, mode=mode, eval_start_ms=None)

    # Export compact pure-JSON model and verify bit-exact inference vs LightGBM
    booster = wf["last_booster"]
    compact = export_booster_to_compact_json(booster, FEATURE_COLS)
    export_path = Path(args.export_model)
    export_path.parent.mkdir(parents=True, exist_ok=True)
    export_path.write_text(json.dumps(compact, ensure_ascii=False, separators=(",", ":")), encoding="utf-8")
    model_size_kb = round(export_path.stat().st_size / 1024.0, 1)

    sample_rows = oos_df[FEATURE_COLS].tail(200).to_numpy(dtype=np.float64)
    lgb_preds = booster.predict(sample_rows)
    t_inf0 = time.perf_counter()
    py_preds = np.array([predict_compact_json(compact, row.tolist()) for row in sample_rows], dtype=np.float64)
    inf_us = ((time.perf_counter() - t_inf0) / max(len(sample_rows), 1)) * 1e6
    max_diff = float(np.max(np.abs(lgb_preds - py_preds)))

    v5_data: Dict[str, Any] = {}
    if args.v5_baseline and Path(args.v5_baseline).exists():
        v5_data = json.loads(Path(args.v5_baseline).read_text(encoding="utf-8"))

    payload = {
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "total_elapsed_sec": round(time.perf_counter() - t_start, 3),
        "oos_start_utc": datetime.fromtimestamp(oos_start_ms / 1000, tz=timezone.utc).strftime("%Y-%m-%d"),
        "oos_end_utc": datetime.fromtimestamp(oos_end_ms / 1000, tz=timezone.utc).strftime("%Y-%m-%d"),
        "one_y_start_utc": "2025-12-27",
        "overall_ml": wf["overall"],
        "folds": wf["folds"],
        "top_features": wf["feature_importances"][:15],
        "export_verification": {
            "model_size_kb": model_size_kb,
            "num_trees": compact["num_trees"],
            "pure_python_max_abs_diff": max_diff,
            "pure_python_latency_us": round(inf_us, 1),
        },
        "backtest_1y": results_1y,
        "backtest_full_oos": results_oos,
        "v5_reference_loaded": bool(v5_data),
    }
    out_path = Path(args.out_json)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")

    print(f"=== Purged Walk-Forward LightGBM Done ({payload['total_elapsed_sec']}s) ===")
    print(f"OOS Window: {payload['oos_start_utc']} -> {payload['oos_end_utc']}")
    print(f"ML Metrics: {json.dumps(payload['overall_ml'], ensure_ascii=False)}")
    print(
        f"JSON Export: {model_size_kb} KB, {compact['num_trees']} trees, "
        f"max_diff={max_diff:.2e}, py_latency={inf_us:.1f} us/bar"
    )
    print("\nTop 10 Features:")
    for item in payload["top_features"][:10]:
        print(f"  {item['feature']:20s} {item['gain_pct']:6.2f}%")

    print("\n--- 1-Year Window (2025-12-27 -> 2026-12-26) ---")
    for sym in COINS:
        for mode, m in results_1y[sym].items():
            print(
                f"  {sym:8s} {mode:16s} ret={m['total_return_pct']:+7.2f}% "
                f"(BH {m['buy_hold_pct']:+6.2f}%) DD={m['max_drawdown_pct']:5.2f}% "
                f"WR={m['win_rate_pct']:5.1f}% PF={m['profit_factor']:4.2f} trades={m['trades']}"
            )

    print(f"\n--- Full OOS Window ({payload['oos_start_utc']} -> {payload['oos_end_utc']}) ---")
    for sym in COINS:
        for mode, m in results_oos[sym].items():
            print(
                f"  {sym:8s} {mode:16s} ret={m['total_return_pct']:+7.2f}% "
                f"(BH {m['buy_hold_pct']:+6.2f}%) DD={m['max_drawdown_pct']:5.2f}% "
                f"WR={m['win_rate_pct']:5.1f}% PF={m['profit_factor']:4.2f} trades={m['trades']}"
            )


if __name__ == "__main__":
    main()
