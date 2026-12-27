"""Run 12-coin stationary Meta-Labeling evaluation on V5 primary signals."""

from __future__ import annotations

import argparse
import json
import time
from datetime import datetime, timezone
from pathlib import Path

import numpy as np

from meta_labeling import (
    STATIONARY_META_FEATURES,
    evaluate_meta_modes,
    extract_v5_candidate_trades,
    load_universe_cache,
    run_meta_walk_forward,
)
from model_pipeline import export_booster_to_compact_json, predict_compact_json


def _print_summary(title: str, block: dict) -> None:
    print(f"\n=== {title} ({len(block['coins'])} coins) ===")
    for mode, m in block["average"].items():
        print(
            f"  {mode:24s} avg_ret={m['avg_ret_pct']:+6.2f}%  avg_DD={m['avg_dd_pct']:5.2f}%  "
            f"avg_WR={m['avg_wr_pct']:5.2f}%  avg_PF={m['avg_pf']:4.2f}  trades={m['total_trades']:4d}  "
            f"ret↑={m['coins_ret_improved']}  dd↓={m['coins_dd_improved']}"
        )
    print("  Core 3 coins:")
    for sym in ("BTCUSDT", "ETHUSDT", "SOLUSDT"):
        if sym not in block["per_coin"]:
            continue
        row = block["per_coin"][sym]
        b = row["v5_baseline"]
        f50 = row["v5_meta_lgbm_filter50"]
        f55 = row["v5_meta_lgbm_filter55"]
        sz = row["v5_meta_lgbm_sizing"]
        lr = row["v5_meta_logreg_filter50"]
        print(
            f"    {sym:8s} base={b['ret_pct']:+6.2f}%(WR {b['wr_pct']:4.1f}%,DD {b['max_dd_pct']:4.1f}%) | "
            f"LGB50={f50['ret_pct']:+6.2f}%(WR {f50['wr_pct']:4.1f}%) | "
            f"LGB55={f55['ret_pct']:+6.2f}%(WR {f55['wr_pct']:4.1f}%) | "
            f"SIZE={sz['ret_pct']:+6.2f}% | LR50={lr['ret_pct']:+6.2f}%"
        )


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--cache-dir", required=True)
    parser.add_argument("--out-json", required=True)
    parser.add_argument("--export-model", required=True)
    args = parser.parse_args()

    t0 = time.perf_counter()
    bars_by_sym, fng_rows = load_universe_cache(args.cache_dir)
    print(f"Loaded {len(bars_by_sym)} coins: {', '.join(sorted(bars_by_sym.keys()))}")

    t_ext = time.perf_counter()
    trades_df = extract_v5_candidate_trades(bars_by_sym, fng_rows)
    ext_sec = time.perf_counter() - t_ext
    print(
        f"Extracted {len(trades_df)} V5 candidate trades in {ext_sec:.2f}s "
        f"(base win rate={trades_df['meta_y'].mean()*100:.2f}%)"
    )

    wf = run_meta_walk_forward(trades_df, STATIONARY_META_FEATURES)
    oos = wf["oos_trades"]
    oos_start_ms = int(oos["signal_ts"].min())
    oos_end_ms = int(oos["signal_ts"].max())
    one_y_ms = int(datetime(2025, 12, 27, 0, 0, tzinfo=timezone.utc).timestamp() * 1000)

    eval_1y = evaluate_meta_modes(oos, start_ms=one_y_ms)
    eval_full = evaluate_meta_modes(oos, start_ms=None)

    booster = wf["last_booster"]
    compact = export_booster_to_compact_json(booster, STATIONARY_META_FEATURES)
    export_path = Path(args.export_model)
    export_path.parent.mkdir(parents=True, exist_ok=True)
    export_path.write_text(json.dumps(compact, ensure_ascii=False, separators=(",", ":")), encoding="utf-8")
    size_kb = round(export_path.stat().st_size / 1024.0, 1)

    sample = oos[STATIONARY_META_FEATURES].tail(200).to_numpy(dtype=np.float64)
    diff = float(np.max(np.abs(booster.predict(sample) - np.array([predict_compact_json(compact, r.tolist()) for r in sample]))))

    payload = {
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "total_elapsed_sec": round(time.perf_counter() - t0, 3),
        "extract_elapsed_sec": round(ext_sec, 3),
        "meta_train_elapsed_sec": wf["train_elapsed_sec"],
        "coins_count": len(bars_by_sym),
        "total_v5_trades": int(len(trades_df)),
        "oos_trades_count": int(len(oos)),
        "oos_start_utc": datetime.fromtimestamp(oos_start_ms / 1000, tz=timezone.utc).strftime("%Y-%m-%d"),
        "oos_end_utc": datetime.fromtimestamp(oos_end_ms / 1000, tz=timezone.utc).strftime("%Y-%m-%d"),
        "folds_count": len(wf["folds"]),
        "lgbm_ml": wf["lgbm_ml"],
        "logreg_ml": wf["logreg_ml"],
        "top_features": wf["top_features"][:12],
        "export_verification": {
            "model_size_kb": size_kb,
            "num_trees": compact["num_trees"],
            "max_abs_diff": diff,
        },
        "eval_1y": eval_1y,
        "eval_full_oos": eval_full,
    }
    Path(args.out_json).write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")

    print(
        f"\nOOS Window: {payload['oos_start_utc']} -> {payload['oos_end_utc']} "
        f"({payload['oos_trades_count']} trades across {payload['folds_count']} folds, "
        f"train={wf['train_elapsed_sec']}s)"
    )
    print(f"Meta-LightGBM: {json.dumps(wf['lgbm_ml'], ensure_ascii=False)}")
    print(f"Meta-LogReg:   {json.dumps(wf['logreg_ml'], ensure_ascii=False)}")
    print(f"JSON Export:   {size_kb} KB, {compact['num_trees']} trees, max_diff={diff:.2e}")
    print("\nTop 10 Stationary Features:")
    for it in payload["top_features"][:10]:
        print(f"  {it['feature']:20s} {it['gain_pct']:6.2f}%")

    _print_summary("1-Year Window (2025-12-27 -> 2026-12-26)", eval_1y)
    _print_summary(f"Full OOS ({payload['oos_start_utc']} -> {payload['oos_end_utc']})", eval_full)


if __name__ == "__main__":
    main()
