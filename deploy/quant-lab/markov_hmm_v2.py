"""V2 asymmetric downside-risk 4H HMM + 30m precision multi-timeframe crypto strategy."""

from __future__ import annotations

import math
from dataclasses import dataclass
from typing import Any, Dict, List, Sequence, Tuple

from markov_hmm import (
    GaussianHMM3,
    STATE_HIGH_RISK,
    STATE_TREND_UP,
    StandardScaler,
    _atr,
    _clamp,
    _ema,
)

BUCKET_4H_MS = 4 * 3600 * 1000
LAST_30M_SLOT_OFFSET_MS = 12600000  # 03:30 offset inside a 4H bucket


def resample_30m_to_4h_causal(
    bars_30m: Sequence[Dict[str, Any]],
) -> Tuple[List[Dict[str, Any]], List[int]]:
    """Aggregate closed 30m candles into closed 4H candles with strict causal visibility.

    Returns (bars_4h, closed_4h_idx_at_30m), where closed_4h_idx_at_30m[i] is the index
    of the latest strictly completed 4H bar at the close of 30m bar i (-1 if none yet).
    """
    bars_4h: List[Dict[str, Any]] = []
    closed_idx_map: List[int] = []
    cur_bucket: int | None = None
    acc: Dict[str, Any] | None = None

    for b in bars_30m:
        open_ms = int(b["open_time_ms"])
        close_ms = int(b.get("close_time_ms") or (open_ms + 1800000 - 1))
        bucket = open_ms // BUCKET_4H_MS
        o = float(b["open"])
        h = float(b["high"])
        l = float(b["low"])
        c = float(b["close"])
        v = float(b.get("volume") or 0.0)
        qv = float(b.get("quote_volume") or (v * c))
        tb = float(b.get("taker_buy_base_vol") if b.get("taker_buy_base_vol") is not None else 0.5 * v)

        # Flush previous incomplete bucket only when a strictly newer bucket starts (gap handling).
        if acc is not None and cur_bucket is not None and bucket != cur_bucket:
            bars_4h.append(acc)
            acc = None
            cur_bucket = None

        if acc is None:
            cur_bucket = bucket
            acc = {
                "open_time_ms": open_ms,
                "close_time_ms": close_ms,
                "open": o,
                "high": h,
                "low": l,
                "close": c,
                "volume": v,
                "quote_volume": qv,
                "taker_buy_base_vol": tb,
            }
        else:
            acc["close_time_ms"] = close_ms
            if h > acc["high"]:
                acc["high"] = h
            if l < acc["low"]:
                acc["low"] = l
            acc["close"] = c
            acc["volume"] += v
            acc["quote_volume"] += qv
            acc["taker_buy_base_vol"] += tb

        if (open_ms % BUCKET_4H_MS) >= LAST_30M_SLOT_OFFSET_MS:
            bars_4h.append(acc)
            acc = None
            cur_bucket = None

        closed_idx_map.append(len(bars_4h) - 1)

    return bars_4h, closed_idx_map


def extract_asymmetric_4h_features(
    bars_4h: Sequence[Dict[str, Any]],
) -> List[List[float] | None]:
    """Extract causal 4H features separating downside crash risk from bullish breakouts.

    Index < 12 returns None (warm-up).
    Dimensions: [ret_4h, down_risk, flow_4h, trend_z].
    """
    n = len(bars_4h)
    if n == 0:
        return []
    closes = [max(float(b["close"]), 1e-12) for b in bars_4h]
    opens = [max(float(b["open"]), 1e-12) for b in bars_4h]
    lows = [max(float(b["low"]), 1e-12) for b in bars_4h]
    ema21 = _ema(closes, 21)
    atrs = _atr(bars_4h, 14)

    rets: List[float] = [0.0] * n
    red_stress: List[float] = [0.0] * n
    flows: List[float] = [0.0] * n

    for i, b in enumerate(bars_4h):
        if i > 0:
            rets[i] = math.log(closes[i] / closes[i - 1])
        body_drop = max(0.0, (opens[i] - closes[i]) / opens[i])
        lower_wick = max(0.0, (min(opens[i], closes[i]) - lows[i]) / opens[i])
        red_stress[i] = body_drop + 0.35 * lower_wick

        vol = float(b.get("volume") or 0.0)
        taker = float(b.get("taker_buy_base_vol") if b.get("taker_buy_base_vol") is not None else 0.5 * vol)
        flows[i] = _clamp((2.0 * taker - vol) / vol, -1.0, 1.0) if vol > 1e-12 else 0.0

    out: List[List[float] | None] = [None] * n
    for i in range(12, n):
        neg_sq = [min(rets[j], 0.0) ** 2 for j in range(i - 11, i + 1)]
        down_semivol = math.sqrt(sum(neg_sq) / 12.0)
        red_6 = sum(red_stress[j] for j in range(i - 5, i + 1)) / 6.0
        down_risk = 0.5 * down_semivol + 0.5 * red_6
        flow_4h = sum(flows[j] for j in range(i - 2, i + 1)) / 3.0
        atr_denom = max(atrs[i], closes[i] * 0.002)
        trend_z = _clamp((closes[i] - ema21[i]) / atr_denom, -4.0, 4.0)
        out[i] = [rets[i], down_risk, flow_4h, trend_z]
    return out


def _compute_metrics_period(
    equity_curve: Sequence[float],
    trade_returns: Sequence[float],
    bars_count: int,
    buy_hold_pct: float,
    periods_per_year: float,
) -> Dict[str, Any]:
    if not equity_curve:
        return {
            "total_return_pct": 0.0,
            "buy_hold_pct": round(buy_hold_pct, 2),
            "max_drawdown_pct": 0.0,
            "calmar": 0.0,
            "sharpe": 0.0,
            "trades": 0,
            "win_rate_pct": 0.0,
            "profit_factor": 0.0,
            "bars": bars_count,
        }
    total_ret = (equity_curve[-1] / max(equity_curve[0], 1e-12) - 1.0) * 100.0
    peak = equity_curve[0]
    max_dd = 0.0
    step_rets: List[float] = []
    for i, eq in enumerate(equity_curve):
        if eq > peak:
            peak = eq
        dd = (peak - eq) / max(peak, 1e-12) * 100.0
        if dd > max_dd:
            max_dd = dd
        if i > 0:
            step_rets.append(eq / max(equity_curve[i - 1], 1e-12) - 1.0)

    calmar = (total_ret / max_dd) if max_dd > 0.05 else (total_ret if total_ret > 0 else 0.0)
    sharpe = 0.0
    if len(step_rets) >= 2:
        mean_sr = sum(step_rets) / len(step_rets)
        var_sr = sum((r - mean_sr) ** 2 for r in step_rets) / len(step_rets)
        std_sr = math.sqrt(max(var_sr, 0.0))
        if std_sr > 1e-12:
            sharpe = (mean_sr / std_sr) * math.sqrt(periods_per_year)

    wins = [r for r in trade_returns if r > 0]
    losses = [r for r in trade_returns if r <= 0]
    win_rate = (len(wins) / len(trade_returns) * 100.0) if trade_returns else 0.0
    gross_win = sum(wins)
    gross_loss = abs(sum(losses))
    pf = (gross_win / gross_loss) if gross_loss > 1e-12 else (99.0 if gross_win > 0 else 0.0)

    return {
        "total_return_pct": round(total_ret, 2),
        "buy_hold_pct": round(buy_hold_pct, 2),
        "max_drawdown_pct": round(max_dd, 2),
        "calmar": round(calmar, 2),
        "sharpe": round(sharpe, 2),
        "trades": len(trade_returns),
        "win_rate_pct": round(win_rate, 1),
        "profit_factor": round(pf, 2),
        "bars": bars_count,
    }


def _flow_per_bar(bars: Sequence[Dict[str, Any]]) -> List[float]:
    out: List[float] = []
    for b in bars:
        v = float(b.get("volume") or 0.0)
        tb = float(b.get("taker_buy_base_vol") if b.get("taker_buy_base_vol") is not None else 0.5 * v)
        out.append(_clamp((2.0 * tb - v) / v, -1.0, 1.0) if v > 1e-12 else 0.0)
    return out


def run_v2_mtf_segment(
    bars_30m: Sequence[Dict[str, Any]],
    bars_4h: Sequence[Dict[str, Any]],
    closed_4h_idx_map: Sequence[int],
    features_4h: Sequence[List[float] | None],
    hmm: GaussianHMM3 | None,
    scaler: StandardScaler | None,
    eval_start: int,
    eval_end: int,
    mode: str = "v2_hmm_mtf",
    fee_bps: float = 10.0,
    temp: float = 2.0,
    up_thresh: float = 0.35,
    risk_entry_cap: float = 0.30,
    risk_exit_thresh: float = 0.55,
    atr_stop_mult: float = 2.5,
    trail_arm_pct: float = 0.04,
    trail_drop_pct: float = 0.035,
    cooldown_bars: int = 6,
    filter_warmup_4h: int = 36,
    initial_equity: float = 1.0,
) -> Dict[str, Any]:
    """Execute one causal 4H-regime + 30m-entry segment [eval_start, eval_end) on 30m bars."""
    closes_30m = [float(b["close"]) for b in bars_30m[:eval_end]]
    opens_30m = [float(b["open"]) for b in bars_30m[:eval_end]]
    ema9_30m = _ema(closes_30m, 9)
    ema21_30m = _ema(closes_30m, 21)
    flow_30m = _flow_per_bar(bars_30m[:eval_end])

    closes_4h = [float(b["close"]) for b in bars_4h]
    ema12_4h = _ema(closes_4h, 12)
    ema26_4h = _ema(closes_4h, 26)
    atr_4h = _atr(bars_4h, 14)

    fee = fee_bps / 10000.0
    last_4h_seen = closed_4h_idx_map[eval_start - 1] if eval_start > 0 else -1
    post_probs: List[float] | None = None
    next_pred: List[float] = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]

    if hmm is not None and scaler is not None and last_4h_seen >= 12:
        w_start = max(12, last_4h_seen - filter_warmup_4h + 1)
        for j in range(w_start, last_4h_seen + 1):
            fv = features_4h[j]
            if fv is not None:
                post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(fv), temp=temp)

    equity = initial_equity
    eq_curve: List[float] = [equity]
    trade_rets: List[float] = []
    trades_log: List[Dict[str, Any]] = []

    in_pos = False
    pos_size = 0.0
    entry_px = 0.0
    entry_idx = -1
    stop_px = 0.0
    peak_px = 0.0
    cooldown_until = -1

    pending_action: str | None = None
    pending_size = 0.0
    pending_stop = 0.0
    pending_reason = ""

    for i in range(eval_start, eval_end):
        fill_px = opens_30m[i] if opens_30m[i] > 0 else closes_30m[i]
        if pending_action == "exit" and in_pos:
            eff_exit = fill_px * (1.0 - fee)
            leg_ret = (eff_exit / entry_px) - 1.0
            equity *= 1.0 + pos_size * leg_ret
            trade_rets.append(pos_size * leg_ret)
            trades_log.append({
                "entry_idx": entry_idx,
                "exit_idx": i,
                "size": round(pos_size, 3),
                "ret_pct": round(pos_size * leg_ret * 100.0, 3),
                "reason": pending_reason,
            })
            if pending_reason in ("stop", "risk_exit"):
                cooldown_until = i + cooldown_bars
            in_pos = False
            pos_size = 0.0
            pending_action = None
        elif pending_action == "enter" and not in_pos:
            in_pos = True
            pos_size = pending_size
            entry_px = fill_px * (1.0 + fee)
            entry_idx = i
            peak_px = fill_px
            stop_px = pending_stop
            pending_action = None

        # Advance 4H HMM belief strictly when a new 4H bar has closed.
        cur_4h_idx = closed_4h_idx_map[i]
        if hmm is not None and scaler is not None and cur_4h_idx > last_4h_seen:
            for j in range(max(last_4h_seen + 1, 12), cur_4h_idx + 1):
                fv = features_4h[j]
                if fv is not None:
                    post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(fv), temp=temp)
            last_4h_seen = cur_4h_idx
        elif cur_4h_idx > last_4h_seen:
            last_4h_seen = cur_4h_idx

        c = closes_30m[i]
        if in_pos:
            if c > peak_px:
                peak_px = c
            mtm_ret = ((c * (1.0 - fee)) / entry_px) - 1.0
            eq_curve.append(equity * (1.0 + pos_size * mtm_ret))
        else:
            eq_curve.append(equity)

        if i >= eval_end - 1 or cur_4h_idx < 26:
            continue

        macro_up = ema12_4h[cur_4h_idx] > ema26_4h[cur_4h_idx]
        cur_atr_4h = max(atr_4h[cur_4h_idx], c * 0.004)

        if in_pos:
            hit_stop = c <= stop_px
            hit_trail = peak_px >= entry_px * (1.0 + trail_arm_pct) and c <= peak_px * (1.0 - trail_drop_pct)
            hit_macro_rev = not macro_up
            hit_risk = (
                mode == "v2_hmm_mtf"
                and post_probs is not None
                and (post_probs[STATE_HIGH_RISK] >= risk_exit_thresh or next_pred[STATE_HIGH_RISK] >= risk_exit_thresh)
            )
            if hit_stop or hit_trail or hit_macro_rev or hit_risk:
                pending_action = "exit"
                pending_reason = (
                    "risk_exit" if hit_risk
                    else ("stop" if hit_stop else ("trail" if hit_trail else "ema4h_rev"))
                )
        elif i >= cooldown_until:
            entry_30m = macro_up and c > ema21_30m[i] and ema9_30m[i] > ema21_30m[i] and flow_30m[i] > 0.0
            if mode == "v2_base_mtf":
                if entry_30m:
                    pending_action = "enter"
                    pending_size = 1.0
                    pending_stop = c - atr_stop_mult * cur_atr_4h
            elif entry_30m and post_probs is not None:
                p_up = post_probs[STATE_TREND_UP]
                p_risk = post_probs[STATE_HIGH_RISK]
                p_risk_nxt = next_pred[STATE_HIGH_RISK]
                if p_up >= up_thresh and p_risk < risk_entry_cap and p_risk_nxt < risk_entry_cap + 0.05:
                    pending_action = "enter"
                    pending_size = _clamp(0.35 + 0.65 * p_up - 0.80 * p_risk, 0.30, 1.0)
                    pending_stop = c - atr_stop_mult * cur_atr_4h

    if in_pos:
        eff_exit = closes_30m[eval_end - 1] * (1.0 - fee)
        leg_ret = (eff_exit / entry_px) - 1.0
        equity *= 1.0 + pos_size * leg_ret
        trade_rets.append(pos_size * leg_ret)
        trades_log.append({
            "entry_idx": entry_idx,
            "exit_idx": eval_end - 1,
            "size": round(pos_size, 3),
            "ret_pct": round(pos_size * leg_ret * 100.0, 3),
            "reason": "segment_end",
        })
        eq_curve[-1] = equity

    return {
        "equity_end": equity,
        "equity_curve": eq_curve,
        "trade_returns": trade_rets,
        "trades_log": trades_log,
        "last_post": post_probs,
        "last_next_pred": next_pred,
    }


def _run_v2_4h_segment(
    bars_4h: Sequence[Dict[str, Any]],
    features_4h: Sequence[List[float] | None],
    hmm: GaussianHMM3 | None,
    scaler: StandardScaler | None,
    eval_start: int,
    eval_end: int,
    mode: str = "v2_hmm_4h",
    fee_bps: float = 10.0,
    temp: float = 2.0,
    up_thresh: float = 0.35,
    risk_entry_cap: float = 0.30,
    risk_exit_thresh: float = 0.55,
    atr_stop_mult: float = 2.5,
    trail_arm_pct: float = 0.04,
    trail_drop_pct: float = 0.035,
    cooldown_bars: int = 2,
    filter_warmup_4h: int = 36,
    initial_equity: float = 1.0,
) -> Dict[str, Any]:
    """Execute one causal pure-4H segment [eval_start, eval_end) for 3-year full-cycle tests."""
    closes = [float(b["close"]) for b in bars_4h[:eval_end]]
    opens = [float(b["open"]) for b in bars_4h[:eval_end]]
    ema12 = _ema(closes, 12)
    ema26 = _ema(closes, 26)
    atrs = _atr(bars_4h[:eval_end], 14)
    fee = fee_bps / 10000.0

    post_probs: List[float] | None = None
    next_pred: List[float] = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]
    if hmm is not None and scaler is not None:
        w_start = max(12, eval_start - filter_warmup_4h)
        for j in range(w_start, eval_start):
            fv = features_4h[j]
            if fv is not None:
                post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(fv), temp=temp)

    equity = initial_equity
    eq_curve: List[float] = [equity]
    trade_rets: List[float] = []
    trades_log: List[Dict[str, Any]] = []

    in_pos = False
    pos_size = 0.0
    entry_px = 0.0
    entry_idx = -1
    stop_px = 0.0
    peak_px = 0.0
    cooldown_until = -1

    pending_action: str | None = None
    pending_size = 0.0
    pending_stop = 0.0
    pending_reason = ""

    for i in range(eval_start, eval_end):
        fill_px = opens[i] if opens[i] > 0 else closes[i]
        if pending_action == "exit" and in_pos:
            eff_exit = fill_px * (1.0 - fee)
            leg_ret = (eff_exit / entry_px) - 1.0
            equity *= 1.0 + pos_size * leg_ret
            trade_rets.append(pos_size * leg_ret)
            trades_log.append({
                "entry_idx": entry_idx,
                "exit_idx": i,
                "size": round(pos_size, 3),
                "ret_pct": round(pos_size * leg_ret * 100.0, 3),
                "reason": pending_reason,
            })
            if pending_reason in ("stop", "risk_exit"):
                cooldown_until = i + cooldown_bars
            in_pos = False
            pos_size = 0.0
            pending_action = None
        elif pending_action == "enter" and not in_pos:
            in_pos = True
            pos_size = pending_size
            entry_px = fill_px * (1.0 + fee)
            entry_idx = i
            peak_px = fill_px
            stop_px = pending_stop
            pending_action = None

        if hmm is not None and scaler is not None and features_4h[i] is not None:
            post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(features_4h[i]), temp=temp)

        c = closes[i]
        if in_pos:
            if c > peak_px:
                peak_px = c
            mtm_ret = ((c * (1.0 - fee)) / entry_px) - 1.0
            eq_curve.append(equity * (1.0 + pos_size * mtm_ret))
        else:
            eq_curve.append(equity)

        if i >= eval_end - 1 or i < 26:
            continue

        macro_up = ema12[i] > ema26[i]
        cur_atr = max(atrs[i], c * 0.004)
        if in_pos:
            hit_stop = c <= stop_px
            hit_trail = peak_px >= entry_px * (1.0 + trail_arm_pct) and c <= peak_px * (1.0 - trail_drop_pct)
            hit_rev = not macro_up
            hit_risk = (
                mode == "v2_hmm_4h"
                and post_probs is not None
                and (post_probs[STATE_HIGH_RISK] >= risk_exit_thresh or next_pred[STATE_HIGH_RISK] >= risk_exit_thresh)
            )
            if hit_stop or hit_trail or hit_rev or hit_risk:
                pending_action = "exit"
                pending_reason = (
                    "risk_exit" if hit_risk
                    else ("stop" if hit_stop else ("trail" if hit_trail else "ema4h_rev"))
                )
        elif i >= cooldown_until and macro_up:
            if mode == "v2_base_4h":
                pending_action = "enter"
                pending_size = 1.0
                pending_stop = c - atr_stop_mult * cur_atr
            elif post_probs is not None:
                p_up = post_probs[STATE_TREND_UP]
                p_risk = post_probs[STATE_HIGH_RISK]
                p_risk_nxt = next_pred[STATE_HIGH_RISK]
                if p_up >= up_thresh and p_risk < risk_entry_cap and p_risk_nxt < risk_entry_cap + 0.05:
                    pending_action = "enter"
                    pending_size = _clamp(0.35 + 0.65 * p_up - 0.80 * p_risk, 0.30, 1.0)
                    pending_stop = c - atr_stop_mult * cur_atr

    if in_pos:
        eff_exit = closes[eval_end - 1] * (1.0 - fee)
        leg_ret = (eff_exit / entry_px) - 1.0
        equity *= 1.0 + pos_size * leg_ret
        trade_rets.append(pos_size * leg_ret)
        trades_log.append({
            "entry_idx": entry_idx,
            "exit_idx": eval_end - 1,
            "size": round(pos_size, 3),
            "ret_pct": round(pos_size * leg_ret * 100.0, 3),
            "reason": "segment_end",
        })
        eq_curve[-1] = equity

    return {
        "equity_end": equity,
        "equity_curve": eq_curve,
        "trade_returns": trade_rets,
        "trades_log": trades_log,
        "last_post": post_probs,
        "last_next_pred": next_pred,
    }


@dataclass
class WalkForwardV2Result:
    mode: str
    folds: int
    total_return_pct: float
    buy_hold_pct: float
    max_drawdown_pct: float
    calmar: float
    sharpe: float
    trades: int
    win_rate_pct: float
    profit_factor: float
    positive_fold_ratio: float
    fold_returns_pct: List[float]
    fold_details: List[Dict[str, Any]]
    latest_post_probs: List[float] | None
    latest_next_probs: List[float] | None


def fit_v2_mtf_folds(
    bars_30m: Sequence[Dict[str, Any]],
    bars_4h: Sequence[Dict[str, Any]],
    features_4h: Sequence[List[float] | None],
    train_bars_30m: int = 2880,
    test_bars_30m: int = 960,
    train_window_4h: int = 360,
    em_max_iter: int = 30,
) -> List[Tuple[int, int, StandardScaler, GaussianHMM3]]:
    """Pre-fit strictly causal 4H HMM models using only 4H bars closed BEFORE each 30m fold."""
    n = len(bars_30m)
    fitted: List[Tuple[int, int, StandardScaler, GaussianHMM3]] = []
    fold_start = max(train_bars_30m, 96)
    while fold_start + 96 <= n:
        fold_end = min(n, fold_start + test_bars_30m)
        cutoff_ms = int(bars_30m[fold_start - 1]["close_time_ms"])
        eligible_idx = [
            j for j, b4 in enumerate(bars_4h)
            if int(b4["close_time_ms"]) <= cutoff_ms and features_4h[j] is not None
        ]
        train_idx = eligible_idx[-train_window_4h:]
        train_rows = [features_4h[j] for j in train_idx if features_4h[j] is not None]
        scaler = StandardScaler.fit(train_rows)
        hmm = GaussianHMM3.fit(scaler.transform(train_rows), max_iter=em_max_iter)
        fitted.append((fold_start, fold_end, scaler, hmm))
        fold_start = fold_end
    return fitted


def run_v2_mtf_walk_forward(
    bars_30m: Sequence[Dict[str, Any]],
    mode: str = "v2_hmm_mtf",
    train_bars_30m: int = 2880,
    test_bars_30m: int = 960,
    train_window_4h: int = 360,
    fee_bps: float = 10.0,
    temp: float = 2.0,
    up_thresh: float = 0.35,
    risk_entry_cap: float = 0.30,
    risk_exit_thresh: float = 0.55,
    atr_stop_mult: float = 2.5,
    em_max_iter: int = 30,
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]] | None = None,
    bars_4h_cache: Tuple[List[Dict[str, Any]], List[int], List[List[float] | None]] | None = None,
) -> WalkForwardV2Result:
    if bars_4h_cache is not None:
        bars_4h, closed_map, feats_4h = bars_4h_cache
    else:
        bars_4h, closed_map = resample_30m_to_4h_causal(bars_30m)
        feats_4h = extract_asymmetric_4h_features(bars_4h)

    if prefit_folds is not None and mode != "v2_base_mtf":
        fold_iter = [(fs, fe, sc, hm) for (fs, fe, sc, hm) in prefit_folds]
    elif mode != "v2_base_mtf":
        fold_iter = fit_v2_mtf_folds(
            bars_30m, bars_4h, feats_4h,
            train_bars_30m=train_bars_30m,
            test_bars_30m=test_bars_30m,
            train_window_4h=train_window_4h,
            em_max_iter=em_max_iter,
        )
    else:
        fold_iter = []
        fold_start = max(train_bars_30m, 96)
        while fold_start + 96 <= len(bars_30m):
            fold_end = min(len(bars_30m), fold_start + test_bars_30m)
            fold_iter.append((fold_start, fold_end, None, None))
            fold_start = fold_end

    eq = 1.0
    agg_curve: List[float] = [eq]
    all_trades: List[float] = []
    fold_rets: List[float] = []
    fold_details: List[Dict[str, Any]] = []
    oos_start_px = None
    oos_end_px = float(bars_30m[-1]["close"]) if bars_30m else 1.0
    last_post = None
    last_pred = None

    for fold_idx, (fs, fe, sc, hm) in enumerate(fold_iter):
        if oos_start_px is None:
            oos_start_px = float(bars_30m[fs]["open"] or bars_30m[fs]["close"])
        oos_end_px = float(bars_30m[fe - 1]["close"])
        seg = run_v2_mtf_segment(
            bars_30m=bars_30m,
            bars_4h=bars_4h,
            closed_4h_idx_map=closed_map,
            features_4h=feats_4h,
            hmm=hm,
            scaler=sc,
            eval_start=fs,
            eval_end=fe,
            mode=mode,
            fee_bps=fee_bps,
            temp=temp,
            up_thresh=up_thresh,
            risk_entry_cap=risk_entry_cap,
            risk_exit_thresh=risk_exit_thresh,
            atr_stop_mult=atr_stop_mult,
            initial_equity=eq,
        )
        fold_ret = (seg["equity_end"] / max(eq, 1e-12) - 1.0) * 100.0
        fold_bh = (
            float(bars_30m[fe - 1]["close"]) / max(float(bars_30m[fs]["open"] or bars_30m[fs]["close"]), 1e-12) - 1.0
        ) * 100.0
        eq = seg["equity_end"]
        agg_curve.extend(seg["equity_curve"][1:])
        all_trades.extend(seg["trade_returns"])
        fold_rets.append(round(fold_ret, 2))
        fold_details.append({
            "fold": fold_idx + 1,
            "start_ms": int(bars_30m[fs]["open_time_ms"]),
            "end_ms": int(bars_30m[fe - 1]["close_time_ms"]),
            "return_pct": round(fold_ret, 2),
            "buy_hold_pct": round(fold_bh, 2),
            "trades": len(seg["trade_returns"]),
        })
        last_post = seg["last_post"]
        last_pred = seg["last_next_pred"]

    bh_total = ((oos_end_px / max(oos_start_px or 1.0, 1e-12)) - 1.0) * 100.0 if oos_start_px else 0.0
    m = _compute_metrics_period(agg_curve, all_trades, len(agg_curve) - 1, bh_total, periods_per_year=48.0 * 365.0)
    pos_ratio = (sum(1 for r in fold_rets if r > 0) / len(fold_rets)) if fold_rets else 0.0
    return WalkForwardV2Result(
        mode=mode,
        folds=len(fold_rets),
        total_return_pct=m["total_return_pct"],
        buy_hold_pct=m["buy_hold_pct"],
        max_drawdown_pct=m["max_drawdown_pct"],
        calmar=m["calmar"],
        sharpe=m["sharpe"],
        trades=m["trades"],
        win_rate_pct=m["win_rate_pct"],
        profit_factor=m["profit_factor"],
        positive_fold_ratio=round(pos_ratio, 3),
        fold_returns_pct=fold_rets,
        fold_details=fold_details,
        latest_post_probs=last_post,
        latest_next_probs=last_pred,
    )


def fit_v2_4h_folds(
    bars_4h: Sequence[Dict[str, Any]],
    train_bars_4h: int = 360,
    test_bars_4h: int = 180,
    em_max_iter: int = 30,
) -> List[Tuple[int, int, StandardScaler, GaussianHMM3]]:
    """Pre-fit strictly causal rolling 4H HMM models for 3-year full-cycle evaluation."""
    features_4h = extract_asymmetric_4h_features(bars_4h)
    fitted: List[Tuple[int, int, StandardScaler, GaussianHMM3]] = []
    fold_start = max(train_bars_4h, 36)
    while fold_start + 30 <= len(bars_4h):
        fold_end = min(len(bars_4h), fold_start + test_bars_4h)
        tr_start = max(12, fold_start - train_bars_4h)
        train_rows = [features_4h[j] for j in range(tr_start, fold_start) if features_4h[j] is not None]
        scaler = StandardScaler.fit(train_rows)
        hmm = GaussianHMM3.fit(scaler.transform(train_rows), max_iter=em_max_iter)
        fitted.append((fold_start, fold_end, scaler, hmm))
        fold_start = fold_end
    return fitted


def run_v2_4h_walk_forward(
    bars_4h: Sequence[Dict[str, Any]],
    mode: str = "v2_hmm_4h",
    train_bars_4h: int = 360,
    test_bars_4h: int = 180,
    fee_bps: float = 10.0,
    temp: float = 2.0,
    up_thresh: float = 0.35,
    risk_entry_cap: float = 0.30,
    risk_exit_thresh: float = 0.55,
    atr_stop_mult: float = 2.5,
    em_max_iter: int = 30,
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]] | None = None,
) -> WalkForwardV2Result:
    features_4h = extract_asymmetric_4h_features(bars_4h)
    if prefit_folds is not None and mode != "v2_base_4h":
        fold_iter = [(fs, fe, sc, hm) for (fs, fe, sc, hm) in prefit_folds]
    elif mode != "v2_base_4h":
        fold_iter = fit_v2_4h_folds(
            bars_4h, train_bars_4h=train_bars_4h, test_bars_4h=test_bars_4h, em_max_iter=em_max_iter
        )
    else:
        fold_iter = []
        fs = max(train_bars_4h, 36)
        while fs + 30 <= len(bars_4h):
            fe = min(len(bars_4h), fs + test_bars_4h)
            fold_iter.append((fs, fe, None, None))
            fs = fe

    eq = 1.0
    agg_curve: List[float] = [eq]
    all_trades: List[float] = []
    fold_rets: List[float] = []
    fold_details: List[Dict[str, Any]] = []
    oos_start_px = None
    oos_end_px = float(bars_4h[-1]["close"]) if bars_4h else 1.0
    last_post = None
    last_pred = None

    for fold_idx, (fs, fe, sc, hm) in enumerate(fold_iter):
        if oos_start_px is None:
            oos_start_px = float(bars_4h[fs]["open"] or bars_4h[fs]["close"])
        oos_end_px = float(bars_4h[fe - 1]["close"])
        seg = _run_v2_4h_segment(
            bars_4h=bars_4h,
            features_4h=features_4h,
            hmm=hm,
            scaler=sc,
            eval_start=fs,
            eval_end=fe,
            mode=mode,
            fee_bps=fee_bps,
            temp=temp,
            up_thresh=up_thresh,
            risk_entry_cap=risk_entry_cap,
            risk_exit_thresh=risk_exit_thresh,
            atr_stop_mult=atr_stop_mult,
            initial_equity=eq,
        )
        fold_ret = (seg["equity_end"] / max(eq, 1e-12) - 1.0) * 100.0
        fold_bh = (
            float(bars_4h[fe - 1]["close"]) / max(float(bars_4h[fs]["open"] or bars_4h[fs]["close"]), 1e-12) - 1.0
        ) * 100.0
        eq = seg["equity_end"]
        agg_curve.extend(seg["equity_curve"][1:])
        all_trades.extend(seg["trade_returns"])
        fold_rets.append(round(fold_ret, 2))
        fold_details.append({
            "fold": fold_idx + 1,
            "start_ms": int(bars_4h[fs]["open_time_ms"]),
            "end_ms": int(bars_4h[fe - 1]["close_time_ms"]),
            "return_pct": round(fold_ret, 2),
            "buy_hold_pct": round(fold_bh, 2),
            "trades": len(seg["trade_returns"]),
        })
        last_post = seg["last_post"]
        last_pred = seg["last_next_pred"]

    bh_total = ((oos_end_px / max(oos_start_px or 1.0, 1e-12)) - 1.0) * 100.0 if oos_start_px else 0.0
    m = _compute_metrics_period(agg_curve, all_trades, len(agg_curve) - 1, bh_total, periods_per_year=6.0 * 365.0)
    pos_ratio = (sum(1 for r in fold_rets if r > 0) / len(fold_rets)) if fold_rets else 0.0
    return WalkForwardV2Result(
        mode=mode,
        folds=len(fold_rets),
        total_return_pct=m["total_return_pct"],
        buy_hold_pct=m["buy_hold_pct"],
        max_drawdown_pct=m["max_drawdown_pct"],
        calmar=m["calmar"],
        sharpe=m["sharpe"],
        trades=m["trades"],
        win_rate_pct=m["win_rate_pct"],
        profit_factor=m["profit_factor"],
        positive_fold_ratio=round(pos_ratio, 3),
        fold_returns_pct=fold_rets,
        fold_details=fold_details,
        latest_post_probs=last_post,
        latest_next_probs=last_pred,
    )


def check_v2_plateau(
    bars_4h: Sequence[Dict[str, Any]],
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]],
    base_up: float = 0.35,
    base_risk_exit: float = 0.55,
    base_atr_stop: float = 2.5,
    fee_bps: float = 10.0,
    temp: float = 2.0,
) -> Dict[str, Any]:
    """Perturb V2 4H thresholds by +-15% to verify parameter robustness."""
    variants = [
        ("base", base_up, base_risk_exit, base_atr_stop),
        ("up_low", round(base_up * 0.85, 3), base_risk_exit, base_atr_stop),
        ("up_high", round(base_up * 1.15, 3), base_risk_exit, base_atr_stop),
        ("risk_low", base_up, round(base_risk_exit * 0.85, 3), base_atr_stop),
        ("risk_high", base_up, round(base_risk_exit * 1.15, 3), base_atr_stop),
        ("stop_tight", base_up, base_risk_exit, round(base_atr_stop * 0.85, 3)),
        ("stop_wide", base_up, base_risk_exit, round(base_atr_stop * 1.15, 3)),
    ]
    rows: List[Dict[str, Any]] = []
    pos_cnt = 0
    for tag, ut, re, ast in variants:
        wf = run_v2_4h_walk_forward(
            bars_4h,
            mode="v2_hmm_4h",
            fee_bps=fee_bps,
            temp=temp,
            up_thresh=ut,
            risk_exit_thresh=re,
            atr_stop_mult=ast,
            prefit_folds=prefit_folds,
        )
        if wf.total_return_pct > 0:
            pos_cnt += 1
        rows.append({
            "variant": tag,
            "up_thresh": ut,
            "risk_exit_thresh": re,
            "atr_stop_mult": ast,
            "total_return_pct": wf.total_return_pct,
            "max_drawdown_pct": wf.max_drawdown_pct,
            "calmar": wf.calmar,
            "sharpe": wf.sharpe,
            "trades": wf.trades,
        })
    mean_ret = sum(r["total_return_pct"] for r in rows) / len(rows)
    mean_dd = sum(r["max_drawdown_pct"] for r in rows) / len(rows)
    return {
        "neighbors": len(rows),
        "positive_ratio": round(pos_cnt / len(rows), 3),
        "mean_return_pct": round(mean_ret, 2),
        "mean_drawdown_pct": round(mean_dd, 2),
        "min_return_pct": round(min(r["total_return_pct"] for r in rows), 2),
        "max_return_pct": round(max(r["total_return_pct"] for r in rows), 2),
        "plateau_passed": (pos_cnt / len(rows) >= 0.70 and mean_ret > 0),
        "rows": rows,
    }
