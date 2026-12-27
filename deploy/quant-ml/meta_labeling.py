"""Direction A: 12-coin stationary Meta-Labeling on V5 primary signals (zero slow macro levels)."""

from __future__ import annotations

import json
import math
import sys
import time
from pathlib import Path
from typing import Any, Dict, List, Sequence, Tuple

import lightgbm as lgb
import numpy as np
import pandas as pd
from sklearn.impute import SimpleImputer
from sklearn.linear_model import LogisticRegression
from sklearn.metrics import brier_score_loss, roc_auc_score
from sklearn.pipeline import Pipeline
from sklearn.preprocessing import StandardScaler as SkStandardScaler

QUANT_LAB_DIR = Path(__file__).resolve().parents[1] / "quant-lab"
if str(QUANT_LAB_DIR) not in sys.path:
    sys.path.insert(0, str(QUANT_LAB_DIR))

from crypto_fetch import align_fng_to_bars_causal
from markov_hmm import (
    GaussianHMM3,
    STATE_CHOP_RANGE,
    STATE_HIGH_RISK,
    STATE_TREND_UP,
    StandardScaler,
    _atr,
    _clamp,
    _ema,
)
from markov_hmm_v2 import extract_asymmetric_4h_features
from markov_hmm_v3 import _rsi

# Strictly stationary relative/microstructure/cross-sectional features (30 total).
# Explicitly excludes slow macro levels (vix_level, spy_ret_5d, dxy_ret_5d, fng_val).
STATIONARY_META_FEATURES: List[str] = [
    # HMM & signal context (5)
    "p_up",
    "p_chop",
    "p_risk",
    "p_risk_nxt",
    "is_rev_sig",
    # Price & trend geometry (8)
    "ret_1",
    "ret_3",
    "ret_6",
    "ret_12",
    "ema_dist_21",
    "ema_dist_55",
    "ema_slope_21",
    "range_pos_24",
    # Asymmetric volatility & candle structure (6)
    "down_semivol_12",
    "up_semivol_12",
    "vol_asym_ratio",
    "red_stress_6",
    "atr_pct_14",
    "candle_body_ratio",
    # Order flow & momentum (5)
    "flow_1",
    "flow_3",
    "flow_12",
    "vol_ratio_12",
    "rsi_14",
    # Cross-sectional 12-coin relative features at exact same timestamp t (6)
    "btc_ret_6",
    "rel_strength_6",
    "rel_strength_24",
    "breadth_up_ratio",
    "cs_ret6_rank",
    "cs_flow3_rank",
]

DEFAULT_UNIVERSE = (
    "BTCUSDT",
    "ETHUSDT",
    "SOLUSDT",
    "BNBUSDT",
    "XRPUSDT",
    "DOGEUSDT",
    "ADAUSDT",
    "AVAXUSDT",
    "LINKUSDT",
    "DOTUSDT",
    "LTCUSDT",
    "NEARUSDT",
)


def load_universe_cache(
    cache_dir: str | Path,
    symbols: Sequence[str] = DEFAULT_UNIVERSE,
    target_bars: int = 6570,
    min_bars: int = 3000,
) -> Tuple[Dict[str, List[Dict[str, Any]]], List[Dict[str, Any]]]:
    root = Path(cache_dir)
    bars_by_sym: Dict[str, List[Dict[str, Any]]] = {}
    for sym in symbols:
        p = root / f"{sym}_4h_{target_bars}.json"
        if not p.exists():
            continue
        bars = json.loads(p.read_text(encoding="utf-8"))
        if len(bars) >= min_bars:
            bars_by_sym[sym] = bars

    fng_path = root / "macro_crypto_fng_1200.json"
    fng_rows = json.loads(fng_path.read_text(encoding="utf-8")) if fng_path.exists() else []
    return bars_by_sym, fng_rows


def _build_cross_sectional_maps(
    bars_by_sym: Dict[str, List[Dict[str, Any]]],
) -> Tuple[Dict[int, float], Dict[int, float], Dict[int, float], Dict[Tuple[str, int], float], Dict[Tuple[str, int], float]]:
    """Precompute strictly causal timestamp-aligned cross-sectional crypto maps."""
    rows: List[Tuple[int, str, float, float, float]] = []
    for sym, bars in bars_by_sym.items():
        n = len(bars)
        closes = np.maximum(np.array([float(b["close"]) for b in bars], dtype=np.float64), 1e-12)
        vols = np.array([float(b.get("volume") or 0.0) for b in bars], dtype=np.float64)
        takers = np.array(
            [
                float(b["taker_buy_base_vol"]) if b.get("taker_buy_base_vol") is not None else 0.5 * float(b.get("volume") or 0.0)
                for b in bars
            ],
            dtype=np.float64,
        )
        flow_raw = np.where(vols > 1e-12, np.clip((2.0 * takers - vols) / np.maximum(vols, 1e-12), -1.0, 1.0), 0.0)
        flow_3 = pd.Series(flow_raw).rolling(3, min_periods=1).mean().to_numpy()
        log_c = np.log(closes)
        for i in range(24, n):
            ts = int(bars[i]["open_time_ms"])
            r6 = float(log_c[i] - log_c[i - 6])
            r24 = float(log_c[i] - log_c[i - 24])
            rows.append((ts, sym, r6, r24, float(flow_3[i])))

    cs_df = pd.DataFrame(rows, columns=["ts", "sym", "ret_6", "ret_24", "flow_3"])
    btc_sub = cs_df[cs_df["sym"] == "BTCUSDT"]
    btc_r6_map = dict(zip(btc_sub["ts"], btc_sub["ret_6"]))
    btc_r24_map = dict(zip(btc_sub["ts"], btc_sub["ret_24"]))
    breadth_map = cs_df.groupby("ts")["ret_6"].apply(lambda s: float((s > 0).mean())).to_dict()

    cs_df["ret6_rank"] = cs_df.groupby("ts")["ret_6"].rank(pct=True)
    cs_df["flow3_rank"] = cs_df.groupby("ts")["flow_3"].rank(pct=True)
    ret6_rank_map = dict(zip(zip(cs_df["sym"], cs_df["ts"]), cs_df["ret6_rank"]))
    flow3_rank_map = dict(zip(zip(cs_df["sym"], cs_df["ts"]), cs_df["flow3_rank"]))
    return btc_r6_map, btc_r24_map, breadth_map, ret6_rank_map, flow3_rank_map


def _compute_coin_arrays(bars: Sequence[Dict[str, Any]]) -> Dict[str, np.ndarray]:
    n = len(bars)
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

    def lag_ret(k: int) -> np.ndarray:
        out = np.zeros(n, dtype=np.float64)
        if n > k:
            out[k:] = log_c[k:] - log_c[:-k]
        return out

    ret_1 = lag_ret(1)
    ret_3 = lag_ret(3)
    ret_6 = lag_ret(6)
    ret_12 = lag_ret(12)
    ret_24 = lag_ret(24)

    ema20 = np.array(_ema(closes.tolist(), 20), dtype=np.float64)
    ema21 = np.array(_ema(closes.tolist(), 21), dtype=np.float64)
    ema50 = np.array(_ema(closes.tolist(), 50), dtype=np.float64)
    ema55 = np.array(_ema(closes.tolist(), 55), dtype=np.float64)
    ema100 = np.array(_ema(closes.tolist(), 100), dtype=np.float64)
    atrs = np.array(_atr(bars, 14), dtype=np.float64)
    rsis = np.array(_rsi(closes.tolist(), 14), dtype=np.float64)

    atr_denom = np.maximum(atrs, closes * 0.002)
    ema_dist_21 = (closes - ema21) / atr_denom
    ema_dist_55 = (closes - ema55) / atr_denom
    ema_slope_21 = np.zeros(n, dtype=np.float64)
    if n > 6:
        ema_slope_21[6:] = (ema21[6:] - ema21[:-6]) / atr_denom[6:]

    body_drop = np.maximum(0.0, (opens - closes) / opens)
    lower_wick = np.maximum(0.0, (np.minimum(opens, closes) - lows) / opens)
    red_stress_raw = body_drop + 0.35 * lower_wick
    candle_body_ratio = (closes - opens) / np.maximum(highs - lows, closes * 1e-6)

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
    flow_3 = pd.Series(flow_raw).rolling(3, min_periods=3).mean().to_numpy()
    flow_12 = pd.Series(flow_raw).rolling(12, min_periods=12).mean().to_numpy()
    vol_ma_12 = pd.Series(vols).rolling(12, min_periods=12).mean().to_numpy()
    vol_ratio_12 = np.clip(vols / np.maximum(vol_ma_12, 1e-9), 0.0, 10.0)

    return {
        "opens": opens,
        "highs": highs,
        "lows": lows,
        "closes": closes,
        "ema20": ema20,
        "ema21": ema21,
        "ema50": ema50,
        "ema55": ema55,
        "ema100": ema100,
        "atrs": atrs,
        "atr_pct_14": atrs / closes,
        "rsis": rsis,
        "ret_1": ret_1,
        "ret_3": ret_3,
        "ret_6": ret_6,
        "ret_12": ret_12,
        "ret_24": ret_24,
        "ema_dist_21": ema_dist_21,
        "ema_dist_55": ema_dist_55,
        "ema_slope_21": ema_slope_21,
        "range_pos_24": range_pos_24,
        "down_semivol_12": down_semivol_12,
        "up_semivol_12": up_semivol_12,
        "vol_asym_ratio": vol_asym_ratio,
        "red_stress_6": red_stress_6,
        "candle_body_ratio": candle_body_ratio,
        "flow_1": flow_raw,
        "flow_3": flow_3,
        "flow_12": flow_12,
        "vol_ratio_12": vol_ratio_12,
    }


def extract_v5_candidate_trades(
    bars_by_sym: Dict[str, List[Dict[str, Any]]],
    fng_rows: Sequence[Dict[str, Any]],
    train_window: int = 1800,
    test_step: int = 360,
    fee_bps: float = 11.0,
    temp: float = 2.0,
    tp1_atr: float = 1.05,
    tp2_atr: float = 2.20,
    tp1_frac: float = 0.65,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.32,
    risk_exit_thresh: float = 0.58,
    fng_greed_cap: float = 75.0,
    fng_drop_block: float = -18.0,
    max_hold: int = 18,
    cooldown_bars: int = 2,
) -> pd.DataFrame:
    """Run exact causal walk-forward V5 logic across all coins and emit every trade event + 30 stationary features."""
    btc_r6_map, btc_r24_map, breadth_map, ret6_rank_map, flow3_rank_map = _build_cross_sectional_maps(bars_by_sym)
    fee = fee_bps / 10000.0
    trade_records: List[Dict[str, Any]] = []

    for sym in sorted(bars_by_sym.keys()):
        bars = bars_by_sym[sym]
        n = len(bars)
        if n < train_window + 60:
            continue

        feats_4h = extract_asymmetric_4h_features(bars)
        fng_tl = align_fng_to_bars_causal(bars, fng_rows)
        arr = _compute_coin_arrays(bars)

        opens = arr["opens"]
        lows = arr["lows"]
        closes = arr["closes"]
        ema20 = arr["ema20"]
        ema21 = arr["ema21"]
        ema50 = arr["ema50"]
        ema100 = arr["ema100"]
        atrs = arr["atrs"]
        rsis = arr["rsis"]
        flows = arr["flow_1"]

        fs = train_window
        while fs < n:
            fe = min(n, fs + test_step)
            tr_start = max(12, fs - train_window)
            train_obs = [feats_4h[j] for j in range(tr_start, fs) if feats_4h[j] is not None]
            if len(train_obs) < 120:
                fs = fe
                continue

            scaler = StandardScaler.fit(train_obs)
            hmm = GaussianHMM3.fit(scaler.transform(train_obs), max_iter=25)

            post_probs: List[float] | None = None
            next_pred: List[float] = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]
            for j in range(max(12, fs - 36), fs):
                if feats_4h[j] is not None:
                    post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(feats_4h[j]), temp=temp)

            in_pos = False
            qty_total = 0.0
            rem_frac = 0.0
            realized = 0.0
            s1_done = False
            entry_px = 0.0
            entry_idx = -1
            signal_idx = -1
            signal_snap: Dict[str, Any] = {}
            stop_px = 0.0
            tp1_px = 0.0
            tp2_px = 0.0
            peak_px = 0.0
            entry_tag = ""
            cooldown_until = -1

            pend: str | None = None
            p_size = 0.0
            p_stop = 0.0
            p_tp1 = 0.0
            p_tp2 = 0.0
            p_reason = ""
            p_tag = ""
            p_sig_idx = -1
            p_snap: Dict[str, Any] = {}

            for i in range(fs, fe):
                fill = float(opens[i]) if opens[i] > 0 else float(closes[i])
                if pend == "exit" and in_pos:
                    part_unit = rem_frac * ((fill * (1.0 - fee) / entry_px) - 1.0)
                    unit_ret = realized + part_unit
                    rec = dict(signal_snap)
                    rec.update(
                        {
                            "entry_idx": entry_idx,
                            "exit_idx": i,
                            "exit_ts": int(bars[i]["open_time_ms"]),
                            "net_ret": float(unit_ret),
                            "weighted_ret": float(qty_total * unit_ret),
                            "meta_y": 1.0 if unit_ret > 0.0 else 0.0,
                            "exit_reason": p_reason,
                        }
                    )
                    trade_records.append(rec)
                    if p_reason in ("stop", "risk_exit"):
                        cooldown_until = i + cooldown_bars
                    in_pos = False
                    pend = None
                elif pend == "partial_tp" and in_pos and not s1_done:
                    realized += tp1_frac * ((fill * (1.0 - fee) / entry_px) - 1.0)
                    rem_frac = max(0.0, 1.0 - tp1_frac)
                    s1_done = True
                    stop_px = max(stop_px, entry_px * (1.0 + 2.5 * fee))
                    pend = None
                elif pend == "enter" and not in_pos:
                    in_pos = True
                    qty_total = p_size
                    rem_frac = 1.0
                    realized = 0.0
                    s1_done = False
                    entry_px = fill * (1.0 + fee)
                    entry_idx = i
                    signal_idx = p_sig_idx
                    signal_snap = p_snap
                    peak_px = fill
                    stop_px = p_stop
                    tp1_px = p_tp1
                    tp2_px = p_tp2
                    entry_tag = p_tag
                    pend = None

                if feats_4h[i] is not None:
                    post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(feats_4h[i]), temp=temp)

                c = float(closes[i])
                if i >= fe - 1 or i < 60 or post_probs is None:
                    continue

                cur_atr = max(float(atrs[i]), c * 0.004)
                p_up = float(post_probs[STATE_TREND_UP])
                p_chop = float(post_probs[STATE_CHOP_RANGE])
                p_risk = float(post_probs[STATE_HIGH_RISK])
                p_risk_nxt = float(next_pred[STATE_HIGH_RISK])
                fng = fng_tl[i]

                if in_pos:
                    if c > peak_px:
                        peak_px = c
                    hit_stop = c <= stop_px
                    hit_risk = p_risk >= risk_exit_thresh or p_risk_nxt >= risk_exit_thresh
                    if hit_stop or hit_risk or (i - entry_idx) >= max_hold:
                        pend = "exit"
                        p_reason = "stop" if hit_stop else ("risk_exit" if hit_risk else "time_stop")
                    elif not s1_done and (c >= tp1_px or (entry_tag == "rev" and c >= ema21[i] and c > entry_px * (1.0 + 2.2 * fee))):
                        pend = "partial_tp"
                    elif s1_done and (c >= tp2_px or c <= peak_px * 0.975):
                        pend = "exit"
                        p_reason = "tp2" if c >= tp2_px else "runner_trail"
                elif i >= cooldown_until:
                    prev_c = float(closes[i - 1])
                    rev_sig = (
                        p_risk < risk_entry_cap
                        and p_risk_nxt < risk_entry_cap + 0.05
                        and (rsis[i] < 38.0 or c < ema21[i] - 1.25 * cur_atr)
                        and (c > opens[i] or c > prev_c)
                        and flows[i] > -0.15
                        and c >= ema100[i] * 0.88
                    )
                    dip_sig = (
                        p_risk < risk_entry_cap
                        and (ema20[i] > ema50[i] or p_up >= 0.45)
                        and (lows[i] <= ema21[i] or rsis[i] < 48.0)
                        and c > opens[i]
                        and flows[i] >= -0.05
                    )
                    if not (rev_sig or dip_sig):
                        continue

                    base_sz = _clamp(0.45 + 0.55 * (1.0 - p_risk) - 0.50 * p_risk, 0.35, 1.0)
                    tag = "rev" if rev_sig else "dip"
                    if fng is not None:
                        if fng["value"] >= fng_greed_cap or fng["chg_5d"] <= fng_drop_block:
                            continue
                        if fng["value"] <= 25.0 and p_risk < 0.25 and flows[i] > 0.0:
                            base_sz = min(1.0, base_sz * 1.15)

                    ts = int(bars[i]["open_time_ms"])
                    btc_r6 = btc_r6_map.get(ts, float(arr["ret_6"][i]))
                    btc_r24 = btc_r24_map.get(ts, float(arr["ret_24"][i]))

                    pend = "enter"
                    p_size = float(base_sz)
                    p_tag = tag
                    p_stop = c - stop_atr * cur_atr
                    p_tp1 = c + tp1_atr * cur_atr
                    p_tp2 = c + tp2_atr * cur_atr
                    p_sig_idx = i
                    p_snap = {
                        "symbol": sym,
                        "signal_idx": i,
                        "signal_ts": ts,
                        "tag": tag,
                        "base_size": float(base_sz),
                        "p_up": p_up,
                        "p_chop": p_chop,
                        "p_risk": p_risk,
                        "p_risk_nxt": p_risk_nxt,
                        "is_rev_sig": 1.0 if rev_sig else 0.0,
                        "ret_1": float(arr["ret_1"][i]),
                        "ret_3": float(arr["ret_3"][i]),
                        "ret_6": float(arr["ret_6"][i]),
                        "ret_12": float(arr["ret_12"][i]),
                        "ema_dist_21": float(arr["ema_dist_21"][i]),
                        "ema_dist_55": float(arr["ema_dist_55"][i]),
                        "ema_slope_21": float(arr["ema_slope_21"][i]),
                        "range_pos_24": float(arr["range_pos_24"][i]),
                        "down_semivol_12": float(arr["down_semivol_12"][i]),
                        "up_semivol_12": float(arr["up_semivol_12"][i]),
                        "vol_asym_ratio": float(arr["vol_asym_ratio"][i]),
                        "red_stress_6": float(arr["red_stress_6"][i]),
                        "atr_pct_14": float(arr["atr_pct_14"][i]),
                        "candle_body_ratio": float(arr["candle_body_ratio"][i]),
                        "flow_1": float(arr["flow_1"][i]),
                        "flow_3": float(arr["flow_3"][i]),
                        "flow_12": float(arr["flow_12"][i]),
                        "vol_ratio_12": float(arr["vol_ratio_12"][i]),
                        "rsi_14": float(rsis[i]),
                        "btc_ret_6": float(btc_r6),
                        "rel_strength_6": float(arr["ret_6"][i] - btc_r6),
                        "rel_strength_24": float(arr["ret_24"][i] - btc_r24),
                        "breadth_up_ratio": float(breadth_map.get(ts, 0.5)),
                        "cs_ret6_rank": float(ret6_rank_map.get((sym, ts), 0.5)),
                        "cs_flow3_rank": float(flow3_rank_map.get((sym, ts), 0.5)),
                    }

            if in_pos:
                unit_ret = realized + rem_frac * ((float(closes[fe - 1]) * (1.0 - fee) / entry_px) - 1.0)
                rec = dict(signal_snap)
                rec.update(
                    {
                        "entry_idx": entry_idx,
                        "exit_idx": fe - 1,
                        "exit_ts": int(bars[fe - 1]["open_time_ms"]),
                        "net_ret": float(unit_ret),
                        "weighted_ret": float(qty_total * unit_ret),
                        "meta_y": 1.0 if unit_ret > 0.0 else 0.0,
                        "exit_reason": "segment_end",
                    }
                )
                trade_records.append(rec)

            fs = fe

    df = pd.DataFrame(trade_records)
    if not df.empty:
        df = df.sort_values(["signal_ts", "symbol"]).reset_index(drop=True)
    return df


def run_meta_walk_forward(
    trades_df: pd.DataFrame,
    feature_cols: Sequence[str] = STATIONARY_META_FEATURES,
    step_days: int = 60,
    min_train_trades: int = 250,
    seed: int = 42,
) -> Dict[str, Any]:
    """Chronological walk-forward meta-training where every training trade closed BEFORE test window starts."""
    t0 = time.perf_counter()
    step_ms = step_days * 86_400_000
    min_ts = int(trades_df["signal_ts"].min())
    max_ts = int(trades_df["signal_ts"].max())

    p_lgbm = np.full(len(trades_df), np.nan, dtype=np.float64)
    p_logreg = np.full(len(trades_df), np.nan, dtype=np.float64)
    fold_stats: List[Dict[str, Any]] = []
    gain_acc = np.zeros(len(feature_cols), dtype=np.float64)
    last_booster: lgb.Booster | None = None

    params = {
        "objective": "binary",
        "learning_rate": 0.03,
        "num_leaves": 7,
        "max_depth": 3,
        "min_child_samples": 35,
        "subsample": 0.8,
        "subsample_freq": 1,
        "colsample_bytree": 0.7,
        "reg_alpha": 2.0,
        "reg_lambda": 10.0,
        "n_jobs": -1,
        "random_state": seed,
        "verbose": -1,
    }

    cur_start = min_ts + 180 * 86_400_000
    while cur_start <= max_ts:
        cur_end = cur_start + step_ms
        # STRICT: training trades must have completely CLOSED before cur_start!
        tr_df = trades_df[trades_df["exit_ts"] < cur_start]
        te_df = trades_df[(trades_df["signal_ts"] >= cur_start) & (trades_df["signal_ts"] < cur_end)]
        if len(tr_df) >= min_train_trades and len(te_df) >= 1:
            X_tr = tr_df[list(feature_cols)].to_numpy(dtype=np.float64)
            y_tr = tr_df["meta_y"].to_numpy(dtype=np.float64)
            X_te = te_df[list(feature_cols)].to_numpy(dtype=np.float64)

            dtrain = lgb.Dataset(X_tr, label=y_tr, feature_name=list(feature_cols))
            booster = lgb.train(params=params, train_set=dtrain, num_boost_round=100)
            pred_g = booster.predict(X_te)
            p_lgbm[te_df.index.to_numpy()] = pred_g
            last_booster = booster

            gains = booster.feature_importance(importance_type="gain")
            gsum = float(np.sum(gains))
            if gsum > 0:
                gain_acc += gains / gsum

            lr_pipe = Pipeline(
                [
                    ("imp", SimpleImputer(strategy="median")),
                    ("sc", SkStandardScaler()),
                    ("lr", LogisticRegression(C=0.2, max_iter=500)),
                ]
            )
            lr_pipe.fit(X_tr, y_tr)
            pred_l = lr_pipe.predict_proba(X_te)[:, 1]
            p_logreg[te_df.index.to_numpy()] = pred_l

            info: Dict[str, Any] = {
                "fold": len(fold_stats) + 1,
                "train_trades": int(len(tr_df)),
                "test_trades": int(len(te_df)),
                "max_train_exit_ts": int(tr_df["exit_ts"].max()),
                "min_test_signal_ts": int(te_df["signal_ts"].min()),
            }
            y_te = te_df["meta_y"].to_numpy(dtype=np.float64)
            if len(y_te) >= 10 and len(np.unique(y_te)) == 2:
                info["lgbm_auc"] = round(float(roc_auc_score(y_te, pred_g)), 4)
                info["logreg_auc"] = round(float(roc_auc_score(y_te, pred_l)), 4)
            fold_stats.append(info)
        cur_start = cur_end

    elapsed = time.perf_counter() - t0
    n_folds = len(fold_stats)
    oos = trades_df.copy()
    oos["p_lgbm"] = p_lgbm
    oos["p_logreg"] = p_logreg
    oos_valid = oos[oos["p_lgbm"].notna()].copy()

    def _ml_summary(prob_col: str) -> Dict[str, Any]:
        if oos_valid.empty:
            return {}
        y = oos_valid["meta_y"].to_numpy(dtype=np.float64)
        p = oos_valid[prob_col].to_numpy(dtype=np.float64)
        r = oos_valid["net_ret"].to_numpy(dtype=np.float64)
        med = float(np.median(p))
        hi = p >= med
        lo = p < med
        return {
            "auc": round(float(roc_auc_score(y, p)), 4) if len(np.unique(y)) == 2 else None,
            "brier": round(float(brier_score_loss(y, p)), 4),
            "base_wr_pct": round(float(np.mean(y) * 100.0), 2),
            "top50_wr_pct": round(float(np.mean(y[hi]) * 100.0), 2),
            "bot50_wr_pct": round(float(np.mean(y[lo]) * 100.0), 2),
            "wr_spread_pct": round(float((np.mean(y[hi]) - np.mean(y[lo])) * 100.0), 2),
            "top50_avg_ret_pct": round(float(np.mean(r[hi]) * 100.0), 3),
            "bot50_avg_ret_pct": round(float(np.mean(r[lo]) * 100.0), 3),
        }

    avg_imp = (gain_acc / max(n_folds, 1)) * 100.0
    top_feats = sorted(
        [{"feature": col, "gain_pct": round(float(val), 2)} for col, val in zip(feature_cols, avg_imp)],
        key=lambda x: x["gain_pct"],
        reverse=True,
    )

    return {
        "oos_trades": oos_valid,
        "folds": fold_stats,
        "train_elapsed_sec": round(elapsed, 3),
        "lgbm_ml": _ml_summary("p_lgbm"),
        "logreg_ml": _ml_summary("p_logreg"),
        "top_features": top_feats,
        "last_booster": last_booster,
    }


def _replay_single_coin(df: pd.DataFrame, mode: str) -> Dict[str, Any]:
    if df.empty:
        return {"ret_pct": 0.0, "max_dd_pct": 0.0, "wr_pct": 0.0, "pf": 0.0, "trades": 0}
    sub = df.sort_values("signal_ts")
    eq = 1.0
    peak = 1.0
    max_dd = 0.0
    rets: List[float] = []

    for _, row in sub.iterrows():
        base_sz = float(row["base_size"])
        net_r = float(row["net_ret"])
        p_g = float(row["p_lgbm"]) if "p_lgbm" in row else 1.0
        p_l = float(row["p_logreg"]) if "p_logreg" in row else 1.0

        sz = 0.0
        if mode == "v5_baseline":
            sz = base_sz
        elif mode == "v5_meta_lgbm_filter50":
            sz = base_sz if p_g >= 0.50 else 0.0
        elif mode == "v5_meta_lgbm_filter55":
            sz = base_sz if p_g >= 0.55 else 0.0
        elif mode == "v5_meta_lgbm_sizing":
            if p_g >= 0.45:
                scale = _clamp(0.5 + 1.5 * (p_g - 0.45), 0.5, 1.25)
                sz = min(1.0, base_sz * scale)
        elif mode == "v5_meta_logreg_filter50":
            sz = base_sz if p_l >= 0.50 else 0.0

        if sz <= 0.0:
            continue
        tr = sz * net_r
        eq *= max(0.01, 1.0 + tr)
        if eq > peak:
            peak = eq
        dd = (peak - eq) / max(peak, 1e-12) * 100.0
        if dd > max_dd:
            max_dd = dd
        rets.append(tr)

    wins = [r for r in rets if r > 0]
    losses = [r for r in rets if r <= 0]
    gw = sum(wins)
    gl = abs(sum(losses))
    pf = gw / gl if gl > 1e-12 else (9.99 if gw > 0 else 0.0)
    return {
        "ret_pct": round((eq - 1.0) * 100.0, 2),
        "max_dd_pct": round(max_dd, 2),
        "wr_pct": round((len(wins) / len(rets) * 100.0) if rets else 0.0, 2),
        "pf": round(min(pf, 9.99), 2),
        "trades": len(rets),
    }


def evaluate_meta_modes(
    oos_trades: pd.DataFrame,
    start_ms: int | None = None,
) -> Dict[str, Any]:
    sub = oos_trades if start_ms is None else oos_trades[oos_trades["signal_ts"] >= start_ms]
    modes = (
        "v5_baseline",
        "v5_meta_lgbm_filter50",
        "v5_meta_lgbm_filter55",
        "v5_meta_lgbm_sizing",
        "v5_meta_logreg_filter50",
    )
    coins = sorted(sub["symbol"].unique().tolist())
    per_coin: Dict[str, Dict[str, Any]] = {}
    avg_by_mode: Dict[str, Any] = {}

    for sym in coins:
        cdf = sub[sub["symbol"] == sym]
        per_coin[sym] = {m: _replay_single_coin(cdf, m) for m in modes}

    for m in modes:
        vals = [per_coin[sym][m] for sym in coins]
        base_vals = [per_coin[sym]["v5_baseline"] for sym in coins]
        improved = sum(1 for v, b in zip(vals, base_vals) if v["ret_pct"] > b["ret_pct"])
        dd_improved = sum(1 for v, b in zip(vals, base_vals) if v["max_dd_pct"] < b["max_dd_pct"])
        avg_by_mode[m] = {
            "avg_ret_pct": round(float(np.mean([v["ret_pct"] for v in vals])), 2) if vals else 0.0,
            "avg_dd_pct": round(float(np.mean([v["max_dd_pct"] for v in vals])), 2) if vals else 0.0,
            "avg_wr_pct": round(float(np.mean([v["wr_pct"] for v in vals])), 2) if vals else 0.0,
            "avg_pf": round(float(np.mean([v["pf"] for v in vals])), 2) if vals else 0.0,
            "total_trades": int(sum(v["trades"] for v in vals)),
            "coins_ret_improved": f"{improved}/{len(coins)}",
            "coins_dd_improved": f"{dd_improved}/{len(coins)}",
        }

    return {"coins": coins, "average": avg_by_mode, "per_coin": per_coin}
