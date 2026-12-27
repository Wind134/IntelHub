"""Purged walk-forward LightGBM pipeline & pure-JSON zero-dependency tree exporter."""

from __future__ import annotations

import math
import time
from typing import Any, Dict, List, Sequence, Tuple

import lightgbm as lgb
import numpy as np
import pandas as pd
from sklearn.metrics import brier_score_loss, roc_auc_score


def sigmoid(x: float) -> float:
    if x >= 0:
        z = math.exp(-x)
        return 1.0 / (1.0 + z)
    z = math.exp(x)
    return z / (1.0 + z)


def _strip_tree_node(node: Dict[str, Any]) -> Dict[str, Any]:
    """Convert LightGBM dump_model node into a minimal JSON-serializable dict."""
    if "leaf_value" in node:
        return {"v": float(node["leaf_value"])}
    return {
        "f": int(node["split_feature"]),
        "t": float(node["threshold"]),
        "d": 1 if node.get("default_left", True) else 0,
        "l": _strip_tree_node(node["left_child"]),
        "r": _strip_tree_node(node["right_child"]),
    }


def export_booster_to_compact_json(
    booster: lgb.Booster,
    feature_cols: Sequence[str],
) -> Dict[str, Any]:
    """Export a binary LightGBM Booster into a dependency-free JSON tree forest."""
    dumped = booster.dump_model()
    trees = [_strip_tree_node(ti["tree_structure"]) for ti in dumped["tree_info"]]
    return {
        "format": "intelhub_lgbm_binary_v1",
        "feature_names": list(feature_cols),
        "num_trees": len(trees),
        "trees": trees,
    }


def _eval_tree(node: Dict[str, Any], row: Sequence[float]) -> float:
    cur = node
    while "v" not in cur:
        val = row[cur["f"]]
        if val is None or (isinstance(val, float) and math.isnan(val)):
            go_left = bool(cur["d"])
        else:
            go_left = val <= cur["t"]
        cur = cur["l"] if go_left else cur["r"]
    return float(cur["v"])


def predict_compact_json(model_dict: Dict[str, Any], row: Sequence[float]) -> float:
    """Pure-Python inference matching LightGBM binary Booster.predict() to < 1e-9."""
    raw = 0.0
    for tree in model_dict["trees"]:
        raw += _eval_tree(tree, row)
    return sigmoid(raw)


def train_predict_purged_walk_forward(
    df: pd.DataFrame,
    feature_cols: Sequence[str],
    train_bars: int = 1800,
    test_bars: int = 360,
    purge_bars: int = 19,
    seed: int = 42,
    n_estimators: int = 160,
) -> Dict[str, Any]:
    """Pooled timestamp-aligned purged walk-forward LightGBM training & OOS evaluation."""
    t0 = time.perf_counter()
    usable = df[df["valid_warmup"]].copy()
    timestamps = np.sort(usable["open_time_ms"].unique())
    n_ts = len(timestamps)
    if n_ts < train_bars + test_bars + purge_bars:
        raise ValueError(f"insufficient timestamps ({n_ts}) for walk-forward window")

    oos_probs = np.full(len(df), np.nan, dtype=np.float64)
    fold_stats: List[Dict[str, Any]] = []
    gain_acc = np.zeros(len(feature_cols), dtype=np.float64)
    n_folds = 0
    last_booster: lgb.Booster | None = None

    params = {
        "objective": "binary",
        "learning_rate": 0.03,
        "num_leaves": 12,
        "max_depth": 4,
        "min_child_samples": 60,
        "subsample": 0.8,
        "subsample_freq": 1,
        "colsample_bytree": 0.7,
        "reg_alpha": 1.0,
        "reg_lambda": 5.0,
        "n_jobs": -1,
        "random_state": seed,
        "verbose": -1,
    }

    start_idx = train_bars
    while start_idx < n_ts:
        train_end_ts = int(timestamps[start_idx - 1])
        train_purge_cutoff_idx = max(0, start_idx - 1 - purge_bars)
        train_cutoff_ts = int(timestamps[train_purge_cutoff_idx])
        test_end_idx = min(n_ts, start_idx + test_bars)
        test_end_ts = int(timestamps[test_end_idx - 1])

        train_mask = (
            usable["valid_warmup"]
            & usable["label"].notna()
            & (usable["open_time_ms"] <= train_cutoff_ts)
        )
        test_mask = (
            usable["valid_warmup"]
            & (usable["open_time_ms"] > train_end_ts)
            & (usable["open_time_ms"] <= test_end_ts)
        )
        train_df = usable.loc[train_mask]
        test_df = usable.loc[test_mask]
        if len(train_df) < 200 or test_df.empty:
            break

        X_tr = train_df[list(feature_cols)].to_numpy(dtype=np.float64)
        y_tr = train_df["label"].to_numpy(dtype=np.float64)
        X_te = test_df[list(feature_cols)].to_numpy(dtype=np.float64)

        dtrain = lgb.Dataset(X_tr, label=y_tr, feature_name=list(feature_cols))
        booster = lgb.train(
            params=params,
            train_set=dtrain,
            num_boost_round=n_estimators,
        )
        preds = booster.predict(X_te)
        oos_probs[test_df.index.to_numpy()] = preds
        last_booster = booster

        # Accumulate normalized gain importance
        gains = booster.feature_importance(importance_type="gain")
        gsum = float(np.sum(gains))
        if gsum > 0:
            gain_acc += gains / gsum
        n_folds += 1

        # Compute fold diagnostics on labeled test rows only
        eval_mask = test_df["label"].notna()
        fold_info: Dict[str, Any] = {
            "fold": n_folds,
            "train_rows": int(len(train_df)),
            "test_rows": int(len(test_df)),
            "train_cutoff_ts": train_cutoff_ts,
            "train_end_ts": train_end_ts,
            "test_start_ts": int(test_df["open_time_ms"].min()),
            "test_end_ts": int(test_df["open_time_ms"].max()),
        }
        if eval_mask.sum() >= 20:
            y_ev = test_df.loc[eval_mask, "label"].to_numpy(dtype=np.float64)
            p_ev = preds[eval_mask.to_numpy()]
            r_ev = test_df.loc[eval_mask, "fwd_net_ret"].to_numpy(dtype=np.float64)
            if len(np.unique(y_ev)) == 2:
                fold_info["auc"] = round(float(roc_auc_score(y_ev, p_ev)), 4)
            else:
                fold_info["auc"] = None
            fold_info["brier"] = round(float(brier_score_loss(y_ev, p_ev)), 4)
            fold_info["ic"] = round(float(np.corrcoef(p_ev, r_ev)[0, 1]), 4) if np.std(p_ev) > 1e-9 and np.std(r_ev) > 1e-9 else 0.0
            fold_info["base_win_rate"] = round(float(np.mean(y_ev) * 100.0), 2)
        fold_stats.append(fold_info)

        start_idx += test_bars

    elapsed = time.perf_counter() - t0

    # Overall OOS metrics
    oos_eval = df.copy()
    oos_eval["pred_prob"] = oos_probs
    labeled_oos = oos_eval[oos_eval["pred_prob"].notna() & oos_eval["label"].notna()]
    overall: Dict[str, Any] = {
        "folds": n_folds,
        "train_elapsed_sec": round(elapsed, 3),
        "oos_rows": int(len(labeled_oos)),
    }
    if not labeled_oos.empty:
        y_all = labeled_oos["label"].to_numpy(dtype=np.float64)
        p_all = labeled_oos["pred_prob"].to_numpy(dtype=np.float64)
        r_all = labeled_oos["fwd_net_ret"].to_numpy(dtype=np.float64)
        overall["auc"] = round(float(roc_auc_score(y_all, p_all)), 4) if len(np.unique(y_all)) == 2 else None
        overall["brier"] = round(float(brier_score_loss(y_all, p_all)), 4)
        overall["ic"] = round(float(np.corrcoef(p_all, r_all)[0, 1]), 4) if np.std(p_all) > 1e-9 and np.std(r_all) > 1e-9 else 0.0
        overall["base_pos_rate_pct"] = round(float(np.mean(y_all) * 100.0), 2)
        thr_top20 = float(np.quantile(p_all, 0.80))
        top20 = p_all >= thr_top20
        overall["top20_precision_pct"] = round(float(np.mean(y_all[top20]) * 100.0), 2)
        overall["top20_avg_fwd_ret_pct"] = round(float(np.mean(r_all[top20]) * 100.0), 3)
        thr_bot20 = float(np.quantile(p_all, 0.20))
        bot20 = p_all <= thr_bot20
        overall["bot20_precision_pct"] = round(float(np.mean(y_all[bot20]) * 100.0), 2)
        overall["bot20_avg_fwd_ret_pct"] = round(float(np.mean(r_all[bot20]) * 100.0), 3)

    avg_imp = (gain_acc / max(n_folds, 1)) * 100.0
    importances = sorted(
        [{"feature": col, "gain_pct": round(float(val), 2)} for col, val in zip(feature_cols, avg_imp)],
        key=lambda x: x["gain_pct"],
        reverse=True,
    )

    return {
        "oos_probs": oos_probs,
        "folds": fold_stats,
        "overall": overall,
        "feature_importances": importances,
        "last_booster": last_booster,
    }
