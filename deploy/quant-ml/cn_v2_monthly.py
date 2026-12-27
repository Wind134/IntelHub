"""Strategy 1 V2: A-share monthly low-turnover + buffer band + PIT fundamental quality."""

from __future__ import annotations

import math
import time
from pathlib import Path
from typing import Any, Dict, List, Sequence

import lightgbm as lgb
import numpy as np
import pandas as pd
from scipy.stats import spearmanr

from cn_features import CN_FEATURE_COLS, build_cn_cross_sectional_features

FINA_COLS = ["roe_dt", "netprofit_yoy", "or_yoy", "grossprofit_margin", "low_debt"]
CN_V2_FEATURE_COLS = [*CN_FEATURE_COLS, *FINA_COLS]


def merge_fina_pit(feat_df: pd.DataFrame, fina_df: pd.DataFrame) -> pd.DataFrame:
    """Strictly point-in-time merge using ann_date < trade_date (never end_date)."""
    out = feat_df.copy()
    if fina_df.empty:
        for c in FINA_COLS:
            out[c] = 0.0
        return out

    f = fina_df.copy()
    f["ts_code"] = f["ts_code"].astype(str)
    f["ann_date"] = f["ann_date"].astype(str)
    f["ann_dt"] = pd.to_datetime(f["ann_date"], format="%Y%m%d", errors="coerce")
    for c in ("roe_dt", "roe", "netprofit_yoy", "or_yoy", "grossprofit_margin", "debt_to_assets"):
        f[c] = pd.to_numeric(f[c], errors="coerce")
    f["roe_dt"] = f["roe_dt"].fillna(f["roe"])
    f["low_debt"] = -f["debt_to_assets"]
    f = f.dropna(subset=["ann_dt"]).sort_values(["ann_dt", "end_date"]).drop_duplicates(["ts_code", "ann_dt"], keep="last")

    out["trade_dt"] = pd.to_datetime(out["trade_date"], format="%Y%m%d", errors="coerce")
    out = out.sort_values("trade_dt").reset_index(drop=True)
    f_sorted = f[["ts_code", "ann_dt", *FINA_COLS]].sort_values("ann_dt").reset_index(drop=True)

    merged = pd.merge_asof(
        out,
        f_sorted,
        left_on="trade_dt",
        right_on="ann_dt",
        by="ts_code",
        direction="backward",
        allow_exact_matches=False,
    )
    merged = merged.drop(columns=["trade_dt", "ann_dt"])

    # Cross-sectionally rank-normalize new fundamental columns to [-1, +1]
    for c in FINA_COLS:
        pct = merged.groupby("trade_date")[c].rank(pct=True)
        merged[c] = (2.0 * pct - 1.0).fillna(0.0).astype(np.float32)

    merged = merged.sort_values(["trade_date", "ts_code"]).reset_index(drop=True)
    return merged


def train_predict_cn_v2_monthly(
    df: pd.DataFrame,
    feature_cols: Sequence[str] = CN_V2_FEATURE_COLS,
    initial_train_days: int = 240,
    step_days: int = 60,
    purge_days: int = 22,
    seed: int = 42,
) -> Dict[str, Any]:
    t0 = time.perf_counter()
    dates = np.sort(df["trade_date"].unique())
    preds = np.full(len(df), np.nan, dtype=np.float64)
    gain_acc = np.zeros(len(feature_cols), dtype=np.float64)
    folds = []

    params = {
        "objective": "regression",
        "learning_rate": 0.03,
        "num_leaves": 15,
        "max_depth": 4,
        "min_child_samples": 200,
        "subsample": 0.8,
        "subsample_freq": 1,
        "colsample_bytree": 0.7,
        "reg_alpha": 2.0,
        "reg_lambda": 10.0,
        "n_jobs": -1,
        "random_state": seed,
        "verbose": -1,
    }

    idx = initial_train_days
    while idx < len(dates):
        cut_idx = max(0, idx - purge_days)
        cut_date = str(dates[cut_idx])
        t_start = str(dates[idx])
        t_end = str(dates[min(len(dates) - 1, idx + step_days - 1)])
        tr = df[(df["trade_date"] <= cut_date) & df["label_rank"].notna()]
        te = df[(df["trade_date"] >= t_start) & (df["trade_date"] <= t_end)]
        if len(tr) < 1000 or te.empty:
            break
        bst = lgb.train(
            params=params,
            train_set=lgb.Dataset(tr[list(feature_cols)].to_numpy(dtype=np.float32), label=tr["label_rank"].to_numpy(dtype=np.float32)),
            num_boost_round=180,
        )
        preds[te.index.to_numpy()] = bst.predict(te[list(feature_cols)].to_numpy(dtype=np.float32))
        gains = bst.feature_importance(importance_type="gain")
        if gains.sum() > 0:
            gain_acc += gains / gains.sum()
        folds.append({"fold": len(folds) + 1, "train_cutoff_idx": cut_idx, "test_start_idx": idx, "test_start_date": t_start, "test_end_date": t_end})
        idx += step_days

    oos = df.copy()
    oos["pred_lgbm"] = preds
    oos = oos[oos["pred_lgbm"].notna()].copy()

    # Pure fundamental quality score (used by v2_quality_avoid_q1)
    oos["quality_score"] = (
        0.35 * oos["roe_dt"] + 0.25 * oos["netprofit_yoy"] + 0.25 * oos["ep_ttm"] + 0.15 * oos["low_debt"]
    )

    ics = []
    for _, grp in oos[oos["fwd_ret"].notna()].groupby("trade_date"):
        if len(grp) >= 30:
            ic, _ = spearmanr(grp["pred_lgbm"], grp["fwd_ret"])
            if math.isfinite(float(ic)):
                ics.append(float(ic))
    ic_arr = np.array(ics) if ics else np.array([0.0])
    ic_info = {
        "mean_ic": round(float(ic_arr.mean()), 4),
        "icir": round(float(ic_arr.mean() / max(ic_arr.std(), 1e-9)), 3),
        "pos_pct": round(float((ic_arr > 0).mean() * 100.0), 1),
        "days": int(len(ics)),
    }

    avg_imp = (gain_acc / max(len(folds), 1)) * 100.0
    top_feats = sorted(
        [{"feature": c, "gain_pct": round(float(v), 2)} for c, v in zip(feature_cols, avg_imp)],
        key=lambda x: x["gain_pct"],
        reverse=True,
    )
    return {
        "oos_df": oos,
        "folds": folds,
        "ic": ic_info,
        "top_features": top_feats,
        "train_elapsed_sec": round(time.perf_counter() - t0, 2),
    }


def _perf_monthly(rets: Sequence[float], periods_per_year: float = 12.2) -> Dict[str, Any]:
    if not rets:
        return {"total_ret_pct": 0.0, "ann_ret_pct": 0.0, "max_dd_pct": 0.0, "sharpe": 0.0, "win_rate_pct": 0.0, "periods": 0}
    eq = 1.0
    peak = 1.0
    max_dd = 0.0
    for r in rets:
        eq *= max(0.01, 1.0 + r)
        peak = max(peak, eq)
        max_dd = max(max_dd, (peak - eq) / max(peak, 1e-12) * 100.0)
    arr = np.array(rets, dtype=np.float64)
    ann = (eq ** (periods_per_year / max(len(arr), 1)) - 1.0) * 100.0
    sh = (float(arr.mean()) / float(arr.std())) * math.sqrt(periods_per_year) if float(arr.std()) > 1e-9 else 0.0
    return {
        "total_ret_pct": round((eq - 1.0) * 100.0, 2),
        "ann_ret_pct": round(ann, 2),
        "max_dd_pct": round(max_dd, 2),
        "sharpe": round(sh, 2),
        "win_rate_pct": round(float((arr > 0).mean() * 100.0), 1),
        "periods": int(len(arr)),
    }


def backtest_cn_buffered_portfolio(
    oos_df: pd.DataFrame,
    score_col: str = "pred_lgbm",
    top_k: int = 20,
    buffer_k: int = 80,
    rebal_step: int = 20,
    buy_cost: float = 0.0013,
    sell_cost: float = 0.0018,
    start_date: str | None = None,
    avoid_q1_col: str | None = None,
    idx_trend_map: Dict[str, bool] | None = None,
) -> Dict[str, Any]:
    """Monthly-rebalanced A-share portfolio with holding buffer band (massive turnover reduction)."""
    sub = oos_df if start_date is None else oos_df[oos_df["trade_date"] >= start_date]
    sub = sub[sub["fwd_ret"].notna()].copy()
    if sub.empty:
        return {"stats": _perf_monthly([]), "avg_turnover_pct": 0.0}

    rebal_dates = np.sort(sub["trade_date"].unique())[::rebal_step]
    holdings: Dict[str, float] = {}
    period_rets: List[float] = []
    turnovers: List[float] = []

    for d in rebal_dates:
        grp = sub[sub["trade_date"] == d].copy()
        if len(grp) < top_k:
            continue
        exposure = 1.0
        if idx_trend_map is not None and not idx_trend_map.get(str(d), True):
            exposure = 0.50

        if avoid_q1_col is not None:
            q_rk = grp[avoid_q1_col].rank(pct=True)
            grp["allowed"] = q_rk >= 0.20
        else:
            grp["allowed"] = True

        grp["score_rank"] = grp[score_col].rank(ascending=False, method="first")
        grp_by_code = grp.set_index("ts_code")

        # Keep locked (limit-down/suspended) OR existing holdings still inside buffer_k & allowed
        kept: List[str] = []
        locked: set[str] = set()
        for code in holdings:
            if code not in grp_by_code.index:
                continue
            row = grp_by_code.loc[code]
            if not bool(row["can_sell_open"]):
                kept.append(code)
                locked.add(code)
            elif bool(row["allowed"]) and float(row["score_rank"]) <= buffer_k:
                kept.append(code)
        kept = kept[:top_k]

        candidates = grp[grp["can_buy_next"] & grp["allowed"]].sort_values(score_col, ascending=False)["ts_code"].tolist()
        for code in candidates:
            if len(kept) >= top_k:
                break
            if code not in kept:
                kept.append(code)

        if not kept:
            continue

        new_w = {c: exposure / len(kept) for c in kept}
        all_codes = set(holdings) | set(new_w)
        buy_turn = sum(max(0.0, new_w.get(c, 0.0) - holdings.get(c, 0.0)) for c in all_codes)
        sell_turn = sum(max(0.0, holdings.get(c, 0.0) - new_w.get(c, 0.0)) for c in all_codes)
        cost = buy_turn * buy_cost + sell_turn * sell_cost
        turnovers.append(0.5 * (buy_turn + sell_turn) * 100.0)

        gross = sum(w * float(grp_by_code.loc[c, "fwd_ret"]) for c, w in new_w.items() if c in grp_by_code.index and math.isfinite(float(grp_by_code.loc[c, "fwd_ret"])))
        period_rets.append(gross - cost)
        holdings = new_w

    return {
        "stats": _perf_monthly(period_rets),
        "avg_turnover_pct": round(float(np.mean(turnovers)), 1) if turnovers else 0.0,
    }
