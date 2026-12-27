"""Strictly causal 4H crypto multi-factor feature builder & triple-barrier labeler."""

from __future__ import annotations

import json
import math
from pathlib import Path
from typing import Any, Dict, List, Sequence, Tuple

import numpy as np
import pandas as pd

DAY_MS = 86_400_000
COINS = ("BTCUSDT", "ETHUSDT", "SOLUSDT")

FEATURE_COLS: List[str] = [
    # Returns & Trend (8)
    "ret_1",
    "ret_3",
    "ret_6",
    "ret_12",
    "ret_24",
    "ema_dist_21",
    "ema_dist_55",
    "ema_slope_21",
    # Asymmetric Volatility & Candle Structure (6)
    "down_semivol_12",
    "up_semivol_12",
    "vol_asym_ratio",
    "red_stress_6",
    "atr_pct_14",
    "range_pos_24",
    # Order Flow & Momentum (5)
    "flow_1",
    "flow_3",
    "flow_12",
    "vol_ratio_12",
    "rsi_14",
    # Cross-Asset Crypto (4)
    "btc_ret_6",
    "rel_strength_6",
    "rel_strength_24",
    "breadth_up_ratio",
    # Macro & Sentiment (strict +24h lag) (5)
    "fng_val",
    "fng_chg_5d",
    "spy_ret_5d",
    "vix_level",
    "dxy_ret_5d",
]


def load_cached_data(cache_dir: str | Path) -> Tuple[
    Dict[str, List[Dict[str, Any]]],
    List[Dict[str, Any]],
    Dict[str, List[Dict[str, Any]]],
]:
    root = Path(cache_dir)
    bars_by_sym: Dict[str, List[Dict[str, Any]]] = {}
    for sym in COINS:
        path = root / f"{sym}_4h_6570.json"
        if path.exists():
            bars_by_sym[sym] = json.loads(path.read_text(encoding="utf-8"))

    fng_path = root / "macro_crypto_fng_1200.json"
    fng_rows = json.loads(fng_path.read_text(encoding="utf-8")) if fng_path.exists() else []

    macro_map = {
        "SPY": "macro_SPY_3y.json",
        "VIX": "macro_IDX_VIX_3y.json",
        "DXY": "macro_DX_Y_NYB_3y.json",
    }
    macro_by_name: Dict[str, List[Dict[str, Any]]] = {}
    for key, fname in macro_map.items():
        p = root / fname
        if p.exists():
            macro_by_name[key] = json.loads(p.read_text(encoding="utf-8"))
    return bars_by_sym, fng_rows, macro_by_name


def _align_daily_causal(
    bar_close_ms: np.ndarray,
    daily_rows: Sequence[Dict[str, Any]],
    value_key: str,
    lag_ms: int = DAY_MS,
) -> Tuple[np.ndarray, np.ndarray]:
    """Strictly causal point-in-time alignment for daily series (returns value and 5-obs diff)."""
    n = len(bar_close_ms)
    vals = np.full(n, np.nan, dtype=np.float64)
    chg5 = np.full(n, np.nan, dtype=np.float64)
    if not daily_rows:
        return vals, chg5

    ordered = sorted(daily_rows, key=lambda r: int(r["ts_ms"]))
    ts_arr = np.array([int(r["ts_ms"]) + lag_ms for r in ordered], dtype=np.int64)
    v_arr = np.array([float(r[value_key]) for r in ordered], dtype=np.float64)

    idx = np.searchsorted(ts_arr, bar_close_ms, side="right") - 1
    valid = idx >= 0
    vals[valid] = v_arr[idx[valid]]
    valid5 = idx >= 5
    chg5[valid5] = v_arr[idx[valid5]] - v_arr[idx[valid5] - 5]
    return vals, chg5


def _align_daily_ret5_causal(
    bar_close_ms: np.ndarray,
    daily_rows: Sequence[Dict[str, Any]],
    value_key: str = "close",
    lag_ms: int = DAY_MS,
) -> np.ndarray:
    n = len(bar_close_ms)
    ret5 = np.full(n, np.nan, dtype=np.float64)
    if not daily_rows:
        return ret5

    ordered = sorted(daily_rows, key=lambda r: int(r["ts_ms"]))
    ts_arr = np.array([int(r["ts_ms"]) + lag_ms for r in ordered], dtype=np.int64)
    v_arr = np.maximum(np.array([float(r[value_key]) for r in ordered], dtype=np.float64), 1e-12)

    idx = np.searchsorted(ts_arr, bar_close_ms, side="right") - 1
    valid5 = idx >= 5
    ret5[valid5] = np.log(v_arr[idx[valid5]] / v_arr[idx[valid5] - 5])
    return ret5


def _ema(arr: np.ndarray, period: int) -> np.ndarray:
    out = np.empty_like(arr, dtype=np.float64)
    out[0] = arr[0]
    k = 2.0 / (period + 1.0)
    for i in range(1, len(arr)):
        out[i] = arr[i] * k + out[i - 1] * (1.0 - k)
    return out


def _atr(high: np.ndarray, low: np.ndarray, close: np.ndarray, period: int = 14) -> np.ndarray:
    tr = np.empty_like(close, dtype=np.float64)
    tr[0] = max(high[0] - low[0], 1e-12)
    for i in range(1, len(close)):
        pc = close[i - 1]
        tr[i] = max(high[i] - low[i], abs(high[i] - pc), abs(low[i] - pc), 1e-12)
    return _ema(tr, period)


def _rsi(close: np.ndarray, period: int = 14) -> np.ndarray:
    n = len(close)
    out = np.full(n, 50.0, dtype=np.float64)
    if n <= period:
        return out
    diff = np.diff(close, prepend=close[0])
    gain = np.where(diff > 0, diff, 0.0)
    loss = np.where(diff < 0, -diff, 0.0)
    avg_g = _ema(gain, period)
    avg_l = _ema(loss, period)
    for i in range(period, n):
        if avg_l[i] <= 1e-12:
            out[i] = 50.0 if avg_g[i] <= 1e-12 else 100.0
        else:
            rs = avg_g[i] / avg_l[i]
            out[i] = 100.0 - 100.0 / (1.0 + rs)
    return out


def _compute_single_coin_frame(
    sym: str,
    bars: Sequence[Dict[str, Any]],
    fng_rows: Sequence[Dict[str, Any]],
    macro_by_name: Dict[str, List[Dict[str, Any]]],
    warmup: int = 60,
) -> pd.DataFrame:
    n = len(bars)
    open_ms = np.array([int(b["open_time_ms"]) for b in bars], dtype=np.int64)
    close_ms = np.array([int(b.get("close_time_ms") or (int(b["open_time_ms"]) + 14_399_999)) for b in bars], dtype=np.int64)
    opens = np.maximum(np.array([float(b["open"]) for b in bars], dtype=np.float64), 1e-12)
    highs = np.maximum(np.array([float(b["high"]) for b in bars], dtype=np.float64), 1e-12)
    lows = np.maximum(np.array([float(b["low"]) for b in bars], dtype=np.float64), 1e-12)
    closes = np.maximum(np.array([float(b["close"]) for b in bars], dtype=np.float64), 1e-12)
    vols = np.array([float(b.get("volume") or 0.0) for b in bars], dtype=np.float64)
    takers = np.array(
        [
            float(b["taker_buy_base_vol"]) if b.get("taker_buy_base_vol") is not None else 0.5 * float(b.get("volume") or 0.0)
            for b in bars
        ],
        dtype=np.float64,
    )

    log_c = np.log(closes)
    ret_1 = np.zeros(n, dtype=np.float64)
    ret_1[1:] = log_c[1:] - log_c[:-1]

    def lag_ret(k: int) -> np.ndarray:
        r = np.zeros(n, dtype=np.float64)
        if n > k:
            r[k:] = log_c[k:] - log_c[:-k]
        return r

    ret_3 = lag_ret(3)
    ret_6 = lag_ret(6)
    ret_12 = lag_ret(12)
    ret_24 = lag_ret(24)

    ema21 = _ema(closes, 21)
    ema55 = _ema(closes, 55)
    atr14 = _atr(highs, lows, closes, 14)
    atr_pct_14 = atr14 / closes
    ema_dist_21 = (closes - ema21) / np.maximum(atr14, closes * 0.002)
    ema_dist_55 = (closes - ema55) / np.maximum(atr14, closes * 0.002)
    ema_slope_21 = np.zeros(n, dtype=np.float64)
    if n > 6:
        ema_slope_21[6:] = (ema21[6:] - ema21[:-6]) / np.maximum(atr14[6:], closes[6:] * 0.002)

    body_drop = np.maximum(0.0, (opens - closes) / opens)
    lower_wick = np.maximum(0.0, (np.minimum(opens, closes) - lows) / opens)
    red_stress_raw = body_drop + 0.35 * lower_wick

    neg_sq = np.minimum(ret_1, 0.0) ** 2
    pos_sq = np.maximum(ret_1, 0.0) ** 2
    down_semivol_12 = np.sqrt(pd.Series(neg_sq).rolling(12, min_periods=12).mean().to_numpy())
    up_semivol_12 = np.sqrt(pd.Series(pos_sq).rolling(12, min_periods=12).mean().to_numpy())
    vol_asym_ratio = down_semivol_12 / np.maximum(up_semivol_12 + 1e-6, 1e-6)
    red_stress_6 = pd.Series(red_stress_raw).rolling(6, min_periods=6).mean().to_numpy()

    roll_hi_24 = pd.Series(highs).rolling(24, min_periods=24).max().to_numpy()
    roll_lo_24 = pd.Series(lows).rolling(24, min_periods=24).min().to_numpy()
    range_pos_24 = (closes - roll_lo_24) / np.maximum(roll_hi_24 - roll_lo_24, 1e-9)

    flow_raw = np.where(vols > 1e-12, np.clip((2.0 * takers - vols) / np.maximum(vols, 1e-12), -1.0, 1.0), 0.0)
    flow_1 = flow_raw
    flow_3 = pd.Series(flow_raw).rolling(3, min_periods=3).mean().to_numpy()
    flow_12 = pd.Series(flow_raw).rolling(12, min_periods=12).mean().to_numpy()
    vol_ma_12 = pd.Series(vols).rolling(12, min_periods=12).mean().to_numpy()
    vol_ratio_12 = np.clip(vols / np.maximum(vol_ma_12, 1e-9), 0.0, 10.0)
    rsi_14 = _rsi(closes, 14)

    fng_val, fng_chg_5d = _align_daily_causal(close_ms, fng_rows, "value", lag_ms=DAY_MS)
    spy_ret_5d = _align_daily_ret5_causal(close_ms, macro_by_name.get("SPY", []), "close", lag_ms=DAY_MS)
    vix_level, _ = _align_daily_causal(close_ms, macro_by_name.get("VIX", []), "close", lag_ms=DAY_MS)
    dxy_ret_5d = _align_daily_ret5_causal(close_ms, macro_by_name.get("DXY", []), "close", lag_ms=DAY_MS)

    df = pd.DataFrame(
        {
            "symbol": sym,
            "bar_idx": np.arange(n, dtype=np.int64),
            "open_time_ms": open_ms,
            "close_time_ms": close_ms,
            "open": opens,
            "high": highs,
            "low": lows,
            "close": closes,
            "atr14": atr14,
            "ret_1": ret_1,
            "ret_3": ret_3,
            "ret_6": ret_6,
            "ret_12": ret_12,
            "ret_24": ret_24,
            "ema_dist_21": ema_dist_21,
            "ema_dist_55": ema_dist_55,
            "ema_slope_21": ema_slope_21,
            "down_semivol_12": down_semivol_12,
            "up_semivol_12": up_semivol_12,
            "vol_asym_ratio": vol_asym_ratio,
            "red_stress_6": red_stress_6,
            "atr_pct_14": atr_pct_14,
            "range_pos_24": range_pos_24,
            "flow_1": flow_1,
            "flow_3": flow_3,
            "flow_12": flow_12,
            "vol_ratio_12": vol_ratio_12,
            "rsi_14": rsi_14,
            "fng_val": fng_val,
            "fng_chg_5d": fng_chg_5d,
            "spy_ret_5d": spy_ret_5d,
            "vix_level": vix_level,
            "dxy_ret_5d": dxy_ret_5d,
        }
    )
    df["valid_warmup"] = df["bar_idx"] >= warmup
    return df


def build_triple_barrier_labels(
    bars: Sequence[Dict[str, Any]],
    atr14: np.ndarray,
    horizon: int = 18,
    tp_atr: float = 2.5,
    sl_atr: float = 1.8,
    min_tp: float = 0.035,
    min_sl: float = 0.025,
    fee_rt: float = 0.0022,
) -> Tuple[np.ndarray, np.ndarray]:
    """Build strictly forward-looking triple-barrier binary labels (conservative SL-first tie-break)."""
    n = len(bars)
    labels = np.full(n, np.nan, dtype=np.float64)
    fwd_ret = np.full(n, np.nan, dtype=np.float64)
    for t in range(n - horizon):
        entry = max(float(bars[t + 1]["open"]), 1e-12)
        atr_val = float(atr14[t]) if t < len(atr14) and math.isfinite(float(atr14[t])) else entry * 0.02
        tp_dist = max(tp_atr * atr_val, entry * min_tp)
        sl_dist = max(sl_atr * atr_val, entry * min_sl)
        tp_px = entry + tp_dist
        sl_px = entry - sl_dist

        hit = 0
        exit_px = max(float(bars[t + horizon]["close"]), 1e-12)
        for j in range(t + 1, t + horizon + 1):
            lo = float(bars[j]["low"])
            hi = float(bars[j]["high"])
            if lo <= sl_px:
                hit = -1
                exit_px = sl_px
                break
            if hi >= tp_px:
                hit = 1
                exit_px = tp_px
                break

        net_r = (exit_px / entry - 1.0) - fee_rt
        fwd_ret[t] = net_r
        if hit == 1:
            labels[t] = 1.0
        elif hit == -1:
            labels[t] = 0.0
        else:
            labels[t] = 1.0 if net_r > 0.003 else 0.0
    return labels, fwd_ret


def build_crypto_4h_features(
    bars_by_sym: Dict[str, List[Dict[str, Any]]],
    fng_rows: Sequence[Dict[str, Any]],
    macro_by_name: Dict[str, List[Dict[str, Any]]],
    warmup: int = 60,
    horizon: int = 18,
    tp_atr: float = 2.5,
    sl_atr: float = 1.8,
) -> pd.DataFrame:
    """Build pooled strictly-causal multi-coin 4H feature & label dataframe."""
    frames: List[pd.DataFrame] = []
    for sym, bars in sorted(bars_by_sym.items()):
        if not bars:
            continue
        f = _compute_single_coin_frame(sym, bars, fng_rows, macro_by_name, warmup=warmup)
        y, fwd_r = build_triple_barrier_labels(
            bars,
            f["atr14"].to_numpy(),
            horizon=horizon,
            tp_atr=tp_atr,
            sl_atr=sl_atr,
        )
        f["label"] = y
        f["fwd_net_ret"] = fwd_r
        frames.append(f)

    if not frames:
        return pd.DataFrame()

    full = pd.concat(frames, ignore_index=True)

    # Strictly causal cross-asset features aligned by exact same 4H bar open_time_ms
    btc_mask = full["symbol"] == "BTCUSDT"
    if btc_mask.any():
        btc_map = full.loc[btc_mask].set_index("open_time_ms")["ret_6"].to_dict()
        btc_map24 = full.loc[btc_mask].set_index("open_time_ms")["ret_24"].to_dict()
        full["btc_ret_6"] = full["open_time_ms"].map(btc_map).fillna(full["ret_6"])
        btc_r24 = full["open_time_ms"].map(btc_map24).fillna(full["ret_24"])
    else:
        full["btc_ret_6"] = full["ret_6"]
        btc_r24 = full["ret_24"]

    full["rel_strength_6"] = full["ret_6"] - full["btc_ret_6"]
    full["rel_strength_24"] = full["ret_24"] - btc_r24
    up_flag = (full["ret_6"] > 0).astype(np.float64)
    breadth = up_flag.groupby(full["open_time_ms"]).transform("mean")
    full["breadth_up_ratio"] = breadth

    full = full.sort_values(["open_time_ms", "symbol"]).reset_index(drop=True)
    return full
