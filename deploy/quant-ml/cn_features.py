"""Strictly causal A-share cross-sectional multi-factor feature engine & T+1 labels."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Dict, List, Sequence, Tuple

import numpy as np
import pandas as pd

CN_FEATURE_COLS: List[str] = [
    # Returns (6)
    "ret_1d",
    "ret_3d",
    "ret_5d",
    "ret_10d",
    "ret_20d",
    "ret_60d",
    # Volatility & Structure (5)
    "vol_20d",
    "down_vol_20d",
    "vol_asym_20d",
    "amihud_20d",
    "pos_20d",
    # Volume & Liquidity (4)
    "turnover_f_5d",
    "turnover_ratio_5_20",
    "vol_ratio",
    "amount_log_20d",
    # Valuation & Size (4)
    "ep_ttm",
    "bp",
    "sp_ttm",
    "log_circ_mv",
    # Main-Force Money Flow (5)
    "net_mf_ratio_1d",
    "net_mf_ratio_5d",
    "net_mf_ratio_20d",
    "elg_lg_ratio_1d",
    "elg_lg_ratio_5d",
    # Intraday Structure (2)
    "intraday_ret",
    "upper_shadow_5d",
]


def load_cn_cache(cache_dir: str | Path) -> Tuple[pd.DataFrame, pd.DataFrame, pd.DataFrame, pd.DataFrame]:
    root = Path(cache_dir)
    panel = pd.read_csv(
        root / "cn_daily_panel.csv.gz",
        dtype={"trade_date": str, "ts_code": str},
    )
    basic = pd.DataFrame(json.loads((root / "stock_basic.json").read_text(encoding="utf-8")))
    idx300 = pd.DataFrame(json.loads((root / "index_000300.json").read_text(encoding="utf-8")))
    idx500 = pd.DataFrame(json.loads((root / "index_000905.json").read_text(encoding="utf-8")))
    for df in (idx300, idx500):
        if not df.empty:
            df["trade_date"] = df["trade_date"].astype(str)
    return panel, basic, idx300, idx500


def _limit_thresholds(ts_code_series: pd.Series) -> Tuple[np.ndarray, np.ndarray]:
    is_20pct = ts_code_series.str.startswith(("300", "301", "688")).to_numpy()
    up_lim = np.where(is_20pct, 1.195, 1.095)
    dn_lim = np.where(is_20pct, 0.805, 0.905)
    return up_lim, dn_lim


def build_cn_cross_sectional_features(
    panel: pd.DataFrame,
    stock_basic: pd.DataFrame,
    top_n_liquid: int = 800,
    min_list_days: int = 60,
    horizon_days: int = 5,
) -> pd.DataFrame:
    """Compute 26 strictly causal rank-normalized A-share factors and T+1 -> T+1+horizon labels."""
    df = panel.copy()
    df["trade_date"] = df["trade_date"].astype(str)
    df = df.sort_values(["ts_code", "trade_date"]).reset_index(drop=True)

    # Merge static name/list_date metadata (ST / delist filtering)
    meta = stock_basic[["ts_code", "name", "list_date"]].drop_duplicates("ts_code").copy()
    meta["is_st_like"] = meta["name"].fillna("").str.contains(r"ST|退", case=False, regex=True)
    df = df.merge(meta[["ts_code", "is_st_like"]], on="ts_code", how="left")
    df["is_st_like"] = df["is_st_like"].fillna(False).astype(bool)

    # Guard positive prices & adj_factor
    for c in ("open", "high", "low", "close", "pre_close", "vol", "amount", "adj_factor"):
        df[c] = pd.to_numeric(df[c], errors="coerce")
    df["adj_factor"] = df.groupby("ts_code")["adj_factor"].ffill().fillna(1.0)
    df["adj_open"] = df["open"] * df["adj_factor"]
    df["adj_high"] = df["high"] * df["adj_factor"]
    df["adj_low"] = df["low"] * df["adj_factor"]
    df["adj_close"] = df["close"] * df["adj_factor"]

    # Trading age count per stock (strictly causal)
    df["days_since_start"] = df.groupby("ts_code").cumcount()

    # Exact A-share limit-up/down flags on current bar
    up_lim, dn_lim = _limit_thresholds(df["ts_code"])
    ratio_open = np.where(df["pre_close"] > 0, df["open"] / df["pre_close"], 1.0)
    df["can_sell_open"] = (df["vol"].fillna(0) > 0) & (ratio_open > dn_lim)
    df["is_open_limit_up"] = (df["vol"].fillna(0) <= 0) | (ratio_open >= up_lim)

    # Vectorized per-stock causal rolling features
    g = df.groupby("ts_code", sort=False)

    log_c = np.log(np.maximum(df["adj_close"].to_numpy(dtype=np.float64), 1e-12))
    df["_log_c"] = log_c
    g = df.groupby("ts_code", sort=False)

    df["ret_1d"] = g["_log_c"].diff(1)
    df["ret_3d"] = g["_log_c"].diff(3)
    df["ret_5d"] = g["_log_c"].diff(5)
    df["ret_10d"] = g["_log_c"].diff(10)
    df["ret_20d"] = g["_log_c"].diff(20)
    df["ret_60d"] = g["_log_c"].diff(60)

    df["_neg_sq"] = np.minimum(df["ret_1d"].fillna(0.0), 0.0) ** 2
    df["_pos_sq"] = np.maximum(df["ret_1d"].fillna(0.0), 0.0) ** 2
    df["_abs_ret_amt"] = df["ret_1d"].abs() / np.maximum(df["amount"].fillna(0.0), 1.0)
    g = df.groupby("ts_code", sort=False)

    df["vol_20d"] = g["ret_1d"].rolling(20, min_periods=15).std().reset_index(level=0, drop=True)
    down_ms = g["_neg_sq"].rolling(20, min_periods=15).mean().reset_index(level=0, drop=True)
    up_ms = g["_pos_sq"].rolling(20, min_periods=15).mean().reset_index(level=0, drop=True)
    df["down_vol_20d"] = np.sqrt(np.maximum(down_ms, 0.0))
    df["vol_asym_20d"] = df["down_vol_20d"] / np.maximum(np.sqrt(np.maximum(up_ms, 0.0)) + 1e-6, 1e-6)
    df["amihud_20d"] = g["_abs_ret_amt"].rolling(20, min_periods=15).mean().reset_index(level=0, drop=True)

    hi_20 = g["adj_high"].rolling(20, min_periods=15).max().reset_index(level=0, drop=True)
    lo_20 = g["adj_low"].rolling(20, min_periods=15).min().reset_index(level=0, drop=True)
    df["pos_20d"] = (df["adj_close"] - lo_20) / np.maximum(hi_20 - lo_20, 1e-9)

    df["turnover_f_5d"] = g["turnover_rate_f"].rolling(5, min_periods=3).mean().reset_index(level=0, drop=True)
    to_20 = g["turnover_rate_f"].rolling(20, min_periods=10).mean().reset_index(level=0, drop=True)
    df["turnover_ratio_5_20"] = df["turnover_f_5d"] / np.maximum(to_20, 1e-6)
    df["vol_ratio"] = pd.to_numeric(df["volume_ratio"], errors="coerce")

    amt_med_20 = g["amount"].rolling(20, min_periods=15).median().reset_index(level=0, drop=True)
    df["_amt_med_20"] = amt_med_20
    df["amount_log_20d"] = np.log1p(np.maximum(amt_med_20.fillna(0.0), 0.0))

    # Valuation (ep / bp / sp handle negative/missing safely) & size
    pe = pd.to_numeric(df["pe_ttm"], errors="coerce")
    pb = pd.to_numeric(df["pb"], errors="coerce")
    ps = pd.to_numeric(df["ps_ttm"], errors="coerce")
    cmv = pd.to_numeric(df["circ_mv"], errors="coerce")
    df["ep_ttm"] = np.where((pe > 0) & np.isfinite(pe), 1.0 / pe, 0.0)
    df["bp"] = np.where((pb > 0) & np.isfinite(pb), 1.0 / pb, 0.0)
    df["sp_ttm"] = np.where((ps > 0) & np.isfinite(ps), 1.0 / ps, 0.0)
    df["log_circ_mv"] = np.log1p(np.maximum(cmv.fillna(0.0), 0.0))

    # Moneyflow normalized by traded amount (Tushare moneyflow amount is in 万元, daily.amount is in 千元 -> *10)
    amt_wan = np.maximum(df["amount"].fillna(0.0) / 10.0, 1.0)
    mf_net = pd.to_numeric(df["net_mf_amount"], errors="coerce").fillna(0.0)
    elg_lg = pd.to_numeric(df["elg_lg_net"], errors="coerce").fillna(0.0)
    df["net_mf_ratio_1d"] = np.clip(mf_net / amt_wan, -1.0, 1.0)
    df["elg_lg_ratio_1d"] = np.clip(elg_lg / amt_wan, -1.0, 1.0)
    g = df.groupby("ts_code", sort=False)
    df["net_mf_ratio_5d"] = g["net_mf_ratio_1d"].rolling(5, min_periods=3).mean().reset_index(level=0, drop=True)
    df["net_mf_ratio_20d"] = g["net_mf_ratio_1d"].rolling(20, min_periods=10).mean().reset_index(level=0, drop=True)
    df["elg_lg_ratio_5d"] = g["elg_lg_ratio_1d"].rolling(5, min_periods=3).mean().reset_index(level=0, drop=True)

    # Intraday candle structure
    df["intraday_ret"] = np.where(df["open"] > 0, (df["close"] - df["open"]) / df["open"], 0.0)
    upper_raw = np.where(
        df["high"] > df["low"],
        (df["high"] - np.maximum(df["open"], df["close"])) / np.maximum(df["high"] - df["low"], 1e-9),
        0.0,
    )
    df["_upper_raw"] = upper_raw
    g = df.groupby("ts_code", sort=False)
    df["upper_shadow_5d"] = g["_upper_raw"].rolling(5, min_periods=3).mean().reset_index(level=0, drop=True)

    # Strict T+1 forward labels & next-day tradability
    g = df.groupby("ts_code", sort=False)
    next_open = g["adj_open"].shift(-1)
    exit_open = g["adj_open"].shift(-(1 + horizon_days))
    next_can_buy = (~g["is_open_limit_up"].shift(-1, fill_value=True).astype(bool)) & (g["vol"].shift(-1).fillna(0) > 0)
    df["can_buy_next"] = next_can_buy.astype(bool)
    df["next_adj_open"] = next_open
    df["fwd_ret"] = np.where((next_open > 0) & (exit_open > 0), exit_open / next_open - 1.0, np.nan)

    # Also build exact 1-day open-to-open return for clean weekly/daily portfolio MTM replay
    df["next_1d_open_ret"] = np.where((next_open > 0) & (g["adj_open"].shift(-2) > 0), g["adj_open"].shift(-2) / next_open - 1.0, np.nan)

    # Point-in-time investable universe: non-ST, listed >= min_list_days, active vol > 0, Top N by trailing 20d median amount
    eligible = (
        (~df["is_st_like"])
        & (df["days_since_start"] >= min_list_days)
        & (df["vol"].fillna(0) > 0)
        & (df["_amt_med_20"].notna())
        & (df["adj_close"] > 0)
    )
    df = df.loc[eligible].copy()
    df["liq_rank"] = df.groupby("trade_date")["_amt_med_20"].rank(ascending=False, method="first")
    df = df.loc[df["liq_rank"] <= top_n_liquid].copy()

    # Cross-sectional rank-normalize all 26 factors into [-1, +1] per trade_date
    for col in CN_FEATURE_COLS:
        pct = df.groupby("trade_date")[col].rank(pct=True)
        df[col] = (2.0 * pct - 1.0).astype(np.float32)

    # Cross-sectional forward return percentile label in [0, 1]
    df["label_rank"] = df.groupby("trade_date")["fwd_ret"].rank(pct=True)

    keep_cols = [
        "trade_date",
        "ts_code",
        "adj_open",
        "adj_close",
        "next_adj_open",
        "can_buy_next",
        "can_sell_open",
        "fwd_ret",
        "label_rank",
        *CN_FEATURE_COLS,
    ]
    out = df[keep_cols].sort_values(["trade_date", "ts_code"]).reset_index(drop=True)
    return out
