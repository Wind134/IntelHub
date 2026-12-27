"""Strategy 2: Cross-asset A-share listed ETF momentum, risk-parity & walk-forward LightGBM rotation."""

from __future__ import annotations

import math
from pathlib import Path
from typing import Any, Dict, List, Sequence, Tuple

import lightgbm as lgb
import numpy as np
import pandas as pd

RISK_ETFS = (
    "510300.SH",  # 沪深300
    "510500.SH",  # 中证500
    "159915.SZ",  # 创业板
    "588000.SH",  # 科创50
    "512890.SH",  # 红利低波
    "513100.SH",  # 纳指100
    "513500.SH",  # 标普500
    "513180.SH",  # 恒生科技
    "518880.SH",  # 黄金
)
BOND_ETFS = ("511260.SH", "511010.SH", "511090.SH")

ETF_NAMES: Dict[str, str] = {
    "510300.SH": "沪深300ETF",
    "510500.SH": "中证500ETF",
    "159915.SZ": "创业板ETF",
    "588000.SH": "科创50ETF",
    "512890.SH": "红利低波ETF",
    "513100.SH": "纳指100ETF",
    "513500.SH": "标普500ETF",
    "513180.SH": "恒生科技ETF",
    "518880.SH": "黄金ETF",
    "511010.SH": "5年国债ETF",
    "511260.SH": "10年国债ETF",
    "511090.SH": "30年国债ETF",
}


def load_etf_panel(csv_path: str | Path) -> pd.DataFrame:
    df = pd.read_csv(csv_path, dtype={"ts_code": str, "trade_date": str})
    for c in ("open", "high", "low", "close", "vol", "amount", "adj_factor"):
        df[c] = pd.to_numeric(df[c], errors="coerce")
    df = df.sort_values(["ts_code", "trade_date"]).reset_index(drop=True)
    df["adj_factor"] = df.groupby("ts_code")["adj_factor"].ffill().fillna(1.0)
    df["adj_open"] = df["open"] * df["adj_factor"]
    df["adj_close"] = df["close"] * df["adj_factor"]
    return df


def _prepare_matrices(df: pd.DataFrame) -> Tuple[List[str], List[str], pd.DataFrame, pd.DataFrame]:
    if "adj_open" not in df.columns or "adj_close" not in df.columns:
        df = df.copy()
        af = pd.to_numeric(df["adj_factor"], errors="coerce").fillna(1.0)
        df["adj_open"] = pd.to_numeric(df["open"], errors="coerce") * af
        df["adj_close"] = pd.to_numeric(df["close"], errors="coerce") * af
    open_mat = df.pivot(index="trade_date", columns="ts_code", values="adj_open").sort_index().ffill()
    close_mat = df.pivot(index="trade_date", columns="ts_code", values="adj_close").sort_index().ffill()
    dates = [str(d) for d in close_mat.index]
    codes = list(close_mat.columns)
    return dates, codes, open_mat, close_mat


def _perf_from_daily_curve(dates: Sequence[str], equity: Sequence[float]) -> Dict[str, Any]:
    if len(equity) < 2:
        return {"total_ret_pct": 0.0, "ann_ret_pct": 0.0, "max_dd_pct": 0.0, "sharpe": 0.0, "calmar": 0.0, "days": len(equity)}
    eq = np.array(equity, dtype=np.float64)
    total_ret = (eq[-1] / max(eq[0], 1e-12) - 1.0) * 100.0
    n_days = len(eq) - 1
    ann_ret = ((eq[-1] / max(eq[0], 1e-12)) ** (244.0 / max(n_days, 1)) - 1.0) * 100.0
    peaks = np.maximum.accumulate(eq)
    dds = (peaks - eq) / np.maximum(peaks, 1e-12) * 100.0
    max_dd = float(np.max(dds))
    rets = eq[1:] / np.maximum(eq[:-1], 1e-12) - 1.0
    sd = float(np.std(rets))
    sharpe = (float(np.mean(rets)) / sd) * math.sqrt(244.0) if sd > 1e-12 else 0.0
    calmar = ann_ret / max(max_dd, 0.5) if max_dd > 0 else 0.0
    return {
        "total_ret_pct": round(total_ret, 2),
        "ann_ret_pct": round(ann_ret, 2),
        "max_dd_pct": round(max_dd, 2),
        "sharpe": round(sharpe, 2),
        "calmar": round(calmar, 2),
        "days": int(n_days),
    }


def _slice_stats(dates: Sequence[str], equity: Sequence[float], start_date: str | None) -> Dict[str, Any]:
    if start_date is None:
        return _perf_from_daily_curve(dates, equity)
    idx = [i for i, d in enumerate(dates) if d >= start_date]
    if len(idx) < 2:
        return _perf_from_daily_curve([], [])
    return _perf_from_daily_curve([dates[i] for i in idx], [equity[i] for i in idx])


def run_etf_strategy(
    df: pd.DataFrame,
    strategy: str = "etf_dual_mom_top2",
    short_lb: int = 20,
    long_lb: int = 60,
    rebal_days: int = 10,
    cost_per_side: float = 0.0003,
    min_age: int = 65,
) -> Dict[str, Any]:
    """Run strictly causal T+1 open ETF rotation backtest (zero stamp duty, 0.06% RT cost)."""
    dates, codes, open_mat, close_mat = _prepare_matrices(df)
    n = len(dates)
    daily_rets = close_mat.pct_change()
    age_mat = close_mat.notna().cumsum()

    # Precompute daily target weights on close of day t -> applied at open of day t+1
    start_idx = max(long_lb + 2, min_age)
    cur_weights: Dict[str, float] = {}
    pending_weights: Dict[str, float] | None = None
    last_rebal_weights: Dict[str, float] = {}
    equity = [1.0]
    eq_dates = [dates[start_idx]]
    turnover_sum = 0.0
    rebal_count = 0

    def _pick_bond_fallback(t: int) -> str:
        best_c = ""
        best_s = -1e9
        for b in BOND_ETFS:
            if b not in close_mat.columns or int(age_mat.iloc[t][b]) < 30:
                continue
            c_now = float(close_mat.iloc[t][b])
            c_prev = float(close_mat.iloc[max(0, t - 20)][b])
            if math.isfinite(c_now) and math.isfinite(c_prev) and c_prev > 0:
                sc = c_now / c_prev - 1.0
                if sc > best_s:
                    best_s = sc
                    best_c = b
        return best_c or (BOND_ETFS[0] if BOND_ETFS[0] in close_mat.columns else codes[0])

    def _compute_target(t: int, prev_w: Dict[str, float]) -> Dict[str, float]:
        bond_fb = _pick_bond_fallback(t)
        if strategy in ("etf_dual_mom_top2", "etf_dual_mom_top3"):
            top_k = 2 if strategy == "etf_dual_mom_top2" else 3
            buf_k = top_k + 1
            scored: List[Tuple[float, str, bool]] = []
            for sym in RISK_ETFS:
                if sym not in close_mat.columns or int(age_mat.iloc[t][sym]) < min_age:
                    continue
                c_now = float(close_mat.iloc[t][sym])
                c_s = float(close_mat.iloc[t - short_lb][sym])
                c_l = float(close_mat.iloc[t - long_lb][sym])
                ma_l = float(close_mat.iloc[t - long_lb + 1 : t + 1][sym].mean())
                vol_s = float(daily_rets.iloc[t - short_lb + 1 : t + 1][sym].std())
                if not all(math.isfinite(x) for x in (c_now, c_s, c_l, ma_l, vol_s)) or c_s <= 0 or c_l <= 0:
                    continue
                r_s = c_now / c_s - 1.0
                r_l = c_now / c_l - 1.0
                score = (0.5 * r_s + 0.5 * r_l) / max(vol_s, 0.005)
                in_trend = (c_now > ma_l) and (r_s > -0.005)
                scored.append((score, sym, in_trend))
            scored.sort(reverse=True)
            top_buf = {s for _, s, tr in scored[:buf_k] if tr}
            chosen = [s for s in prev_w if s in top_buf and s in RISK_ETFS][:top_k]
            for _, s, tr in scored:
                if len(chosen) >= top_k:
                    break
                if tr and s not in chosen:
                    chosen.append(s)
            w: Dict[str, float] = {}
            slot_w = 1.0 / top_k
            for s in chosen:
                w[s] = slot_w
            rem = 1.0 - sum(w.values())
            if rem > 1e-6:
                w[bond_fb] = w.get(bond_fb, 0.0) + rem
            return w

        # etf_risk_parity_trend
        inv_vols: Dict[str, float] = {}
        for sym in RISK_ETFS:
            if sym not in close_mat.columns or int(age_mat.iloc[t][sym]) < min_age:
                continue
            c_now = float(close_mat.iloc[t][sym])
            ma_l = float(close_mat.iloc[t - long_lb + 1 : t + 1][sym].mean())
            vol_l = float(daily_rets.iloc[t - short_lb + 1 : t + 1][sym].std())
            if math.isfinite(c_now) and math.isfinite(ma_l) and math.isfinite(vol_l) and c_now > ma_l and vol_l > 0:
                inv_vols[sym] = 1.0 / max(vol_l, 0.004)
        if not inv_vols:
            return {bond_fb: 1.0}
        tot_iv = sum(inv_vols.values())
        w = {s: min(0.35, iv / tot_iv) for s, iv in inv_vols.items()}
        rem = 1.0 - sum(w.values())
        if rem > 1e-6:
            w[bond_fb] = w.get(bond_fb, 0.0) + rem
        return w

    for t in range(start_idx, n):
        # 1) Apply pending rebalance at OPEN of day t (using exact open-to-open holding transition)
        if pending_weights is not None:
            all_syms = set(cur_weights.keys()) | set(pending_weights.keys())
            one_way_turn = 0.5 * sum(abs(pending_weights.get(s, 0.0) - cur_weights.get(s, 0.0)) for s in all_syms)
            fee = sum(abs(pending_weights.get(s, 0.0) - cur_weights.get(s, 0.0)) for s in all_syms) * cost_per_side
            turnover_sum += one_way_turn
            rebal_count += 1
            cur_weights = pending_weights
            last_rebal_weights = dict(cur_weights)
            pending_weights = None
        else:
            fee = 0.0

        # 2) Compute daily portfolio MTM return (close[t]/close[t-1]) minus rebalance fee
        if t > start_idx:
            day_r = 0.0
            for sym, w in cur_weights.items():
                if sym in daily_rets.columns:
                    r = float(daily_rets.iloc[t][sym])
                    if math.isfinite(r):
                        day_r += w * r
            equity.append(equity[-1] * max(0.01, 1.0 + day_r - fee))
            eq_dates.append(dates[t])

        # 3) Signal on close of day t every rebal_days -> execute next day
        if (t - start_idx) % rebal_days == 0 and t < n - 1:
            pending_weights = _compute_target(t, cur_weights)

    # Latest live target allocation as of final bar close
    latest_target = _compute_target(n - 1, cur_weights)
    avg_ann_turn = (turnover_sum / max((n - start_idx) / 244.0, 0.1)) * 100.0

    return {
        "strategy": strategy,
        "dates": eq_dates,
        "equity": equity,
        "avg_ann_turnover_pct": round(avg_ann_turn, 1),
        "rebal_count": rebal_count,
        "full": _slice_stats(eq_dates, equity, None),
        "recent_2y": _slice_stats(eq_dates, equity, "20241226"),
        "recent_1y": _slice_stats(eq_dates, equity, "20251226"),
        "latest_weights": {
            f"{s} {ETF_NAMES.get(s, '')}".strip(): round(w * 100.0, 1)
            for s, w in sorted(latest_target.items(), key=lambda kv: kv[1], reverse=True)
        },
        "last_date": dates[-1],
        "first_date": eq_dates[0],
    }


def run_etf_lgbm_walk_forward(
    df: pd.DataFrame,
    rebal_days: int = 10,
    cost_per_side: float = 0.0003,
    train_days: int = 240,
    step_days: int = 60,
    purge_days: int = 12,
) -> Dict[str, Any]:
    """Purged walk-forward LightGBM ranker across the 12 cross-asset ETFs."""
    dates, codes, open_mat, close_mat = _prepare_matrices(df)
    rets = close_mat.pct_change()
    rows = []
    for sym in codes:
        c = close_mat[sym]
        o = open_mat[sym]
        r1 = c.pct_change(1)
        r5 = c.pct_change(5)
        r20 = c.pct_change(20)
        r60 = c.pct_change(60)
        vol20 = r1.rolling(20).std()
        ma60 = c.rolling(60).mean()
        dist60 = (c / ma60) - 1.0
        fwd = (o.shift(-(rebal_days + 1)) / o.shift(-1)) - 1.0
        sub = pd.DataFrame(
            {
                "trade_date": dates,
                "ts_code": sym,
                "r5": r5.to_numpy(),
                "r20": r20.to_numpy(),
                "r60": r60.to_numpy(),
                "vol20": vol20.to_numpy(),
                "dist60": dist60.to_numpy(),
                "mom_adj": ((0.5 * r20 + 0.5 * r60) / vol20.clip(lower=0.005)).to_numpy(),
                "fwd_ret": fwd.to_numpy(),
            }
        )
        rows.append(sub.dropna(subset=["r60", "vol20"]))

    feat = pd.concat(rows, ignore_index=True).sort_values(["trade_date", "ts_code"]).reset_index(drop=True)
    fcols = ["r5", "r20", "r60", "vol20", "dist60", "mom_adj"]
    feat["label_rank"] = feat.groupby("trade_date")["fwd_ret"].rank(pct=True)

    f_dates = np.sort(feat["trade_date"].unique())
    preds = np.full(len(feat), np.nan, dtype=np.float64)
    idx = train_days
    while idx < len(f_dates):
        cut = str(f_dates[max(0, idx - purge_days)])
        t_start = str(f_dates[idx])
        t_end = str(f_dates[min(len(f_dates) - 1, idx + step_days - 1)])
        tr = feat[(feat["trade_date"] <= cut) & feat["label_rank"].notna()]
        te = feat[(feat["trade_date"] >= t_start) & (feat["trade_date"] <= t_end)]
        if len(tr) >= 200 and not te.empty:
            bst = lgb.train(
                params={
                    "objective": "regression",
                    "max_depth": 3,
                    "num_leaves": 6,
                    "min_child_samples": 40,
                    "learning_rate": 0.03,
                    "reg_lambda": 10.0,
                    "verbose": -1,
                },
                train_set=lgb.Dataset(tr[fcols].to_numpy(dtype=np.float32), label=tr["label_rank"].to_numpy(dtype=np.float32)),
                num_boost_round=80,
            )
            preds[te.index.to_numpy()] = bst.predict(te[fcols].to_numpy(dtype=np.float32))
        idx += step_days

    feat["pred"] = preds
    oos = feat[feat["pred"].notna()].copy()
    oos_dates = sorted(oos["trade_date"].unique())
    cur_w: Dict[str, float] = {}
    pending_w: Dict[str, float] | None = None
    eq = [1.0]
    eq_dates = [oos_dates[0]]
    daily_rets_idx = close_mat.pct_change()
    for i, d in enumerate(oos_dates):
        fee = 0.0
        # 1) Execute signal generated at previous day's close
        if pending_w is not None:
            all_s = set(cur_w) | set(pending_w)
            fee = sum(abs(pending_w.get(s, 0.0) - cur_w.get(s, 0.0)) for s in all_s) * cost_per_side
            cur_w = pending_w
            pending_w = None
        # 2) Mark-to-market day d return with pre-existing holdings
        if i > 0:
            r = sum(w * (float(daily_rets_idx.loc[d, s]) if math.isfinite(float(daily_rets_idx.loc[d, s])) else 0.0) for s, w in cur_w.items())
            eq.append(eq[-1] * max(0.01, 1.0 + r - fee))
            eq_dates.append(d)
        # 3) Generate new signal at close of day d -> fill next trading day
        if i % rebal_days == 0 and i < len(oos_dates) - 1:
            g = oos[oos["trade_date"] == d].sort_values("pred", ascending=False)
            top = g.head(2)["ts_code"].tolist()
            pending_w = {s: 0.5 for s in top}

    return {
        "strategy": "etf_lgbm_wf",
        "full": _slice_stats(eq_dates, eq, None),
        "recent_2y": _slice_stats(eq_dates, eq, "20241226"),
        "recent_1y": _slice_stats(eq_dates, eq, "20251226"),
        "first_date": eq_dates[0],
        "last_date": eq_dates[-1],
    }


def compute_etf_benchmarks(df: pd.DataFrame, start_date: str) -> Dict[str, Dict[str, Any]]:
    dates, codes, _, close_mat = _prepare_matrices(df)
    idx = [i for i, d in enumerate(dates) if d >= start_date]
    b_dates = [dates[i] for i in idx]
    sub_c = close_mat.iloc[idx].ffill()
    sub_r = sub_c.pct_change().fillna(0.0)

    def _from_rets(rs: Sequence[float]) -> Dict[str, Dict[str, Any]]:
        eq = [1.0]
        for r in rs[1:]:
            eq.append(eq[-1] * (1.0 + r))
        return {
            "full": _slice_stats(b_dates, eq, None),
            "recent_2y": _slice_stats(b_dates, eq, "20241226"),
            "recent_1y": _slice_stats(b_dates, eq, "20251226"),
        }

    out = {
        "csi300_etf": _from_rets(sub_r["510300.SH"].tolist()),
        "csi500_etf": _from_rets(sub_r["510500.SH"].tolist()),
        "gold_etf": _from_rets(sub_r["518880.SH"].tolist()),
        "nasdaq_etf": _from_rets(sub_r["513100.SH"].tolist()),
        "bond10y_etf": _from_rets(sub_r["511260.SH"].tolist()),
        "bal_60_40": _from_rets((0.6 * sub_r["510300.SH"] + 0.4 * sub_r["511260.SH"]).tolist()),
        "ew_all_12": _from_rets(sub_r.mean(axis=1).tolist()),
    }
    return out


def run_etf_plateau(df: pd.DataFrame) -> List[Dict[str, Any]]:
    rows = []
    for s_lb, l_lb in ((15, 45), (20, 60), (25, 75)):
        for rb in (5, 10, 20):
            res = run_etf_strategy(df, "etf_dual_mom_top2", short_lb=s_lb, long_lb=l_lb, rebal_days=rb)
            rows.append(
                {
                    "lookback": f"{s_lb}/{l_lb}",
                    "rebal_days": rb,
                    "full_ann_pct": res["full"]["ann_ret_pct"],
                    "full_dd_pct": res["full"]["max_dd_pct"],
                    "full_sharpe": res["full"]["sharpe"],
                    "recent_2y_ret_pct": res["recent_2y"]["total_ret_pct"],
                    "recent_1y_ret_pct": res["recent_1y"]["total_ret_pct"],
                }
            )
    return rows
