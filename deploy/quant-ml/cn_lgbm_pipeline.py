"""Purged walk-forward A-share cross-sectional LightGBM ranker & realistic T+1 backtester."""

from __future__ import annotations

import math
import time
from typing import Any, Dict, List, Sequence, Tuple

import lightgbm as lgb
import numpy as np
import pandas as pd
from scipy.stats import spearmanr
from sklearn.impute import SimpleImputer
from sklearn.linear_model import Ridge
from sklearn.pipeline import Pipeline

from model_pipeline import _eval_tree, export_booster_to_compact_json


def predict_regression_compact_json(model_dict: Dict[str, Any], row: Sequence[float]) -> float:
    raw = 0.0
    for tree in model_dict["trees"]:
        raw += _eval_tree(tree, row)
    return raw


def train_predict_cn_walk_forward(
    df: pd.DataFrame,
    feature_cols: Sequence[str],
    initial_train_days: int = 240,
    step_days: int = 60,
    purge_days: int = 7,
    seed: int = 42,
    n_estimators: int = 200,
) -> Dict[str, Any]:
    """Chronological purged walk-forward LightGBM + Ridge cross-sectional factor training."""
    t0 = time.perf_counter()
    dates = np.sort(df["trade_date"].unique())
    n_dates = len(dates)
    if n_dates < initial_train_days + step_days + purge_days:
        raise ValueError(f"insufficient trading dates ({n_dates}) for walk-forward")

    pred_lgbm = np.full(len(df), np.nan, dtype=np.float64)
    pred_ridge = np.full(len(df), np.nan, dtype=np.float64)
    folds: List[Dict[str, Any]] = []
    gain_acc = np.zeros(len(feature_cols), dtype=np.float64)
    last_booster: lgb.Booster | None = None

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

    test_start_idx = initial_train_days
    while test_start_idx < n_dates:
        train_cutoff_idx = max(0, test_start_idx - purge_days)
        train_cutoff_date = str(dates[train_cutoff_idx])
        test_start_date = str(dates[test_start_idx])
        test_end_idx = min(n_dates, test_start_idx + step_days)
        test_end_date = str(dates[test_end_idx - 1])

        tr_mask = (df["trade_date"] <= train_cutoff_date) & df["label_rank"].notna()
        te_mask = (df["trade_date"] >= test_start_date) & (df["trade_date"] <= test_end_date)
        tr_df = df.loc[tr_mask]
        te_df = df.loc[te_mask]
        if len(tr_df) < 1000 or te_df.empty:
            break

        X_tr = tr_df[list(feature_cols)].to_numpy(dtype=np.float32)
        y_tr = tr_df["label_rank"].to_numpy(dtype=np.float32)
        X_te = te_df[list(feature_cols)].to_numpy(dtype=np.float32)

        dtrain = lgb.Dataset(X_tr, label=y_tr, feature_name=list(feature_cols))
        booster = lgb.train(params=params, train_set=dtrain, num_boost_round=n_estimators)
        p_g = booster.predict(X_te)
        pred_lgbm[te_df.index.to_numpy()] = p_g
        last_booster = booster

        gains = booster.feature_importance(importance_type="gain")
        gsum = float(np.sum(gains))
        if gsum > 0:
            gain_acc += gains / gsum

        ridge = Pipeline([("imp", SimpleImputer(strategy="median")), ("ridge", Ridge(alpha=100.0))])
        ridge.fit(X_tr, y_tr)
        p_r = ridge.predict(X_te)
        pred_ridge[te_df.index.to_numpy()] = p_r

        folds.append(
            {
                "fold": len(folds) + 1,
                "train_cutoff_date": train_cutoff_date,
                "train_cutoff_idx": train_cutoff_idx,
                "test_start_date": test_start_date,
                "test_start_idx": test_start_idx,
                "test_end_date": test_end_date,
                "train_rows": int(len(tr_df)),
                "test_rows": int(len(te_df)),
            }
        )
        test_start_idx += step_days

    elapsed = time.perf_counter() - t0

    oos = df.copy()
    oos["pred_lgbm"] = pred_lgbm
    oos["pred_ridge"] = pred_ridge
    oos_valid = oos[oos["pred_lgbm"].notna()].copy()

    def _calc_ic(col: str) -> Dict[str, Any]:
        daily_ics: List[float] = []
        sub = oos_valid[oos_valid["fwd_ret"].notna()]
        for _, grp in sub.groupby("trade_date", sort=True):
            if len(grp) < 30:
                continue
            ic, _ = spearmanr(grp[col], grp["fwd_ret"])
            if math.isfinite(float(ic)):
                daily_ics.append(float(ic))
        if not daily_ics:
            return {"mean_ic": 0.0, "std_ic": 0.0, "icir": 0.0, "pos_pct": 0.0, "days": 0}
        arr = np.array(daily_ics, dtype=np.float64)
        mu = float(np.mean(arr))
        sd = float(np.std(arr))
        return {
            "mean_ic": round(mu, 4),
            "std_ic": round(sd, 4),
            "icir": round(mu / sd, 3) if sd > 1e-9 else 0.0,
            "pos_pct": round(float(np.mean(arr > 0) * 100.0), 1),
            "days": int(len(arr)),
        }

    # 5-quintile weekly monotonicity using non-overlapping 5-day rebalance dates
    def _calc_quintiles(col: str) -> List[Dict[str, Any]]:
        sub = oos_valid[oos_valid["fwd_ret"].notna()]
        rebal_dates = np.sort(sub["trade_date"].unique())[::5]
        q_rets: Dict[int, List[float]] = {q: [] for q in range(1, 6)}
        for d in rebal_dates:
            grp = sub[sub["trade_date"] == d]
            if len(grp) < 50:
                continue
            try:
                buckets = pd.qcut(grp[col].rank(method="first"), 5, labels=[1, 2, 3, 4, 5])
            except Exception:
                continue
            for q in range(1, 6):
                q_rets[q].append(float(grp.loc[buckets == q, "fwd_ret"].mean()))
        out = []
        for q in range(1, 6):
            rs = q_rets[q]
            if rs:
                comp = float(np.prod([1.0 + r for r in rs]))
                ann = (comp ** (50.0 / max(len(rs), 1)) - 1.0) * 100.0
                avg_wk = float(np.mean(rs) * 100.0)
            else:
                comp, ann, avg_wk = 1.0, 0.0, 0.0
            out.append({"quintile": f"Q{q}", "cum_ret_pct": round((comp - 1.0) * 100.0, 2), "ann_ret_pct": round(ann, 2), "avg_5d_ret_pct": round(avg_wk, 3), "periods": len(rs)})
        return out

    avg_imp = (gain_acc / max(len(folds), 1)) * 100.0
    top_feats = sorted(
        [{"feature": c, "gain_pct": round(float(v), 2)} for c, v in zip(feature_cols, avg_imp)],
        key=lambda x: x["gain_pct"],
        reverse=True,
    )

    return {
        "oos_df": oos_valid,
        "folds": folds,
        "train_elapsed_sec": round(elapsed, 3),
        "lgbm_ic": _calc_ic("pred_lgbm"),
        "ridge_ic": _calc_ic("pred_ridge"),
        "lgbm_quintiles": _calc_quintiles("pred_lgbm"),
        "top_features": top_feats,
        "last_booster": last_booster,
    }


def _perf_stats(weekly_rets: Sequence[float], periods_per_year: float = 50.0) -> Dict[str, Any]:
    if not weekly_rets:
        return {"total_ret_pct": 0.0, "ann_ret_pct": 0.0, "max_dd_pct": 0.0, "sharpe": 0.0, "win_rate_pct": 0.0, "periods": 0}
    eq = 1.0
    peak = 1.0
    max_dd = 0.0
    for r in weekly_rets:
        eq *= max(0.01, 1.0 + r)
        if eq > peak:
            peak = eq
        dd = (peak - eq) / max(peak, 1e-12) * 100.0
        if dd > max_dd:
            max_dd = dd
    arr = np.array(weekly_rets, dtype=np.float64)
    ann_ret = (eq ** (periods_per_year / max(len(arr), 1)) - 1.0) * 100.0
    sd = float(np.std(arr))
    sharpe = (float(np.mean(arr)) / sd) * math.sqrt(periods_per_year) if sd > 1e-9 else 0.0
    return {
        "total_ret_pct": round((eq - 1.0) * 100.0, 2),
        "ann_ret_pct": round(ann_ret, 2),
        "max_dd_pct": round(max_dd, 2),
        "sharpe": round(sharpe, 2),
        "win_rate_pct": round(float(np.mean(arr > 0) * 100.0), 1),
        "periods": int(len(arr)),
    }


def backtest_cn_weekly_portfolio(
    oos_df: pd.DataFrame,
    score_col: str,
    top_k: int = 20,
    buy_cost: float = 0.0013,   # 0.03% commission + 0.10% slippage
    sell_cost: float = 0.0018,  # 0.03% commission + 0.05% stamp duty + 0.10% slippage
    start_date: str | None = None,
    idx_trend_map: Dict[str, bool] | None = None,
) -> Dict[str, Any]:
    """Weekly-rebalanced T+1 open portfolio backtest respecting limit-up/down & exact turnover costs."""
    sub = oos_df if start_date is None else oos_df[oos_df["trade_date"] >= start_date]
    sub = sub[sub["fwd_ret"].notna()].copy()
    if sub.empty:
        return {"stats": _perf_stats([]), "avg_turnover_pct": 0.0}

    rebal_dates = np.sort(sub["trade_date"].unique())[::5]
    holdings: Dict[str, float] = {}  # ts_code -> weight
    weekly_rets: List[float] = []
    turnovers: List[float] = []

    for d in rebal_dates:
        grp = sub[sub["trade_date"] == d]
        if len(grp) < top_k:
            continue
        exposure = 1.0
        if idx_trend_map is not None and not idx_trend_map.get(str(d), True):
            exposure = 0.50

        # Lock existing holdings that cannot sell at open (limit-down / suspended)
        grp_by_code = grp.set_index("ts_code")
        locked: Dict[str, float] = {}
        for code, w in holdings.items():
            if code in grp_by_code.index and not bool(grp_by_code.loc[code, "can_sell_open"]):
                locked[code] = w

        target_codes = list(locked.keys())
        ranked_buyable = grp[grp["can_buy_next"]].sort_values(score_col, ascending=False)["ts_code"].tolist()
        for code in ranked_buyable:
            if len(target_codes) >= top_k:
                break
            if code not in locked:
                target_codes.append(code)

        if not target_codes:
            continue

        free_budget = max(0.0, exposure - sum(locked.values()))
        new_picks = [c for c in target_codes if c not in locked]
        new_weights: Dict[str, float] = dict(locked)
        if new_picks and free_budget > 0:
            w_each = free_budget / len(new_picks)
            for c in new_picks:
                new_weights[c] = w_each

        # Turnover = exact sum of buys & sells across portfolio
        all_codes = set(holdings.keys()) | set(new_weights.keys())
        buy_turn = sum(max(0.0, new_weights.get(c, 0.0) - holdings.get(c, 0.0)) for c in all_codes)
        sell_turn = sum(max(0.0, holdings.get(c, 0.0) - new_weights.get(c, 0.0)) for c in all_codes)
        cost = buy_turn * buy_cost + sell_turn * sell_cost
        turnovers.append((buy_turn + sell_turn) * 0.5 * 100.0)

        # Portfolio return over the next 5 trading days (T+1 open -> T+6 open)
        gross_ret = 0.0
        for code, w in new_weights.items():
            if code in grp_by_code.index:
                r = float(grp_by_code.loc[code, "fwd_ret"])
                if math.isfinite(r):
                    gross_ret += w * r
        weekly_rets.append(gross_ret - cost)
        holdings = new_weights

    stats = _perf_stats(weekly_rets)
    return {
        "stats": stats,
        "avg_turnover_pct": round(float(np.mean(turnovers)), 1) if turnovers else 0.0,
    }


def compute_index_weekly_benchmark(
    idx_df: pd.DataFrame,
    rebal_dates: Sequence[str],
) -> Dict[str, Any]:
    if idx_df.empty or len(rebal_dates) < 2:
        return _perf_stats([])
    ordered = idx_df.sort_values("trade_date").reset_index(drop=True)
    date_to_pos = {str(d): i for i, d in enumerate(ordered["trade_date"].astype(str))}
    rets: List[float] = []
    for d in rebal_dates:
        pos = date_to_pos.get(str(d))
        if pos is None or pos + 6 >= len(ordered):
            continue
        o1 = float(ordered.loc[pos + 1, "open"])
        o2 = float(ordered.loc[pos + 6, "open"])
        if o1 > 0 and o2 > 0:
            rets.append(o2 / o1 - 1.0)
    return _perf_stats(rets)


def compute_universe_ew_benchmark(oos_df: pd.DataFrame, start_date: str | None = None) -> Dict[str, Any]:
    sub = oos_df if start_date is None else oos_df[oos_df["trade_date"] >= start_date]
    sub = sub[sub["fwd_ret"].notna()]
    rebal_dates = np.sort(sub["trade_date"].unique())[::5]
    rets = [float(sub[sub["trade_date"] == d]["fwd_ret"].mean()) for d in rebal_dates]
    return _perf_stats(rets)
