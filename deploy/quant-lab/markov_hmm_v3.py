"""V3 high-win-rate Markov-shielded pullback/reversion strategies with staged profit taking."""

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
from markov_hmm_v2 import (
    _flow_per_bar,
    extract_asymmetric_4h_features,
    fit_v2_4h_folds,
    fit_v2_mtf_folds,
    resample_30m_to_4h_causal,
)


def _rsi(closes: Sequence[float], period: int = 14) -> List[float]:
    """Strictly causal Wilder RSI aligned with `closes`."""
    n = len(closes)
    if n == 0:
        return []
    out = [50.0] * n
    if n < period + 1:
        return out
    gains = 0.0
    losses = 0.0
    for i in range(1, period + 1):
        delta = closes[i] - closes[i - 1]
        if delta >= 0:
            gains += delta
        else:
            losses -= delta
    avg_gain = gains / period
    avg_loss = losses / period
    out[period] = 100.0 if avg_loss <= 1e-12 else 100.0 - (100.0 / (1.0 + avg_gain / avg_loss))
    for i in range(period + 1, n):
        delta = closes[i] - closes[i - 1]
        gain = delta if delta > 0 else 0.0
        loss = -delta if delta < 0 else 0.0
        avg_gain = (avg_gain * (period - 1) + gain) / period
        avg_loss = (avg_loss * (period - 1) + loss) / period
        out[i] = 100.0 if avg_loss <= 1e-12 else 100.0 - (100.0 / (1.0 + avg_gain / avg_loss))
    return out


def _compute_v3_metrics(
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
            "avg_win_pct": 0.0,
            "avg_loss_pct": 0.0,
            "payoff_ratio": 0.0,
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
    avg_win = (sum(wins) / len(wins) * 100.0) if wins else 0.0
    avg_loss = (sum(losses) / len(losses) * 100.0) if losses else 0.0
    payoff = (avg_win / abs(avg_loss)) if abs(avg_loss) > 1e-9 else (99.0 if avg_win > 0 else 0.0)

    return {
        "total_return_pct": round(total_ret, 2),
        "buy_hold_pct": round(buy_hold_pct, 2),
        "max_drawdown_pct": round(max_dd, 2),
        "calmar": round(calmar, 2),
        "sharpe": round(sharpe, 2),
        "trades": len(trade_returns),
        "win_rate_pct": round(win_rate, 1),
        "profit_factor": round(pf, 2),
        "avg_win_pct": round(avg_win, 2),
        "avg_loss_pct": round(avg_loss, 2),
        "payoff_ratio": round(payoff, 2),
        "bars": bars_count,
    }


def _run_v3_4h_segment(
    bars_4h: Sequence[Dict[str, Any]],
    features_4h: Sequence[List[float] | None],
    hmm: GaussianHMM3 | None,
    scaler: StandardScaler | None,
    eval_start: int,
    eval_end: int,
    mode: str = "v3_hmm_rev",
    fee_bps: float = 10.0,
    temp: float = 2.0,
    rsi_entry: float = 38.0,
    dip_atr: float = 1.25,
    tp1_atr: float = 1.15,
    tp2_atr: float = 2.40,
    tp1_frac: float = 0.65,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.30,
    risk_exit_thresh: float = 0.58,
    max_hold: int = 20,
    cooldown_bars: int = 2,
    filter_warmup_4h: int = 36,
    initial_equity: float = 1.0,
) -> Dict[str, Any]:
    """Execute one causal 4H high-win-rate segment with staged partial TP + breakeven runner."""
    closes = [float(b["close"]) for b in bars_4h[:eval_end]]
    opens = [float(b["open"]) for b in bars_4h[:eval_end]]
    lows = [float(b["low"]) for b in bars_4h[:eval_end]]
    ema20 = _ema(closes, 20)
    ema21 = _ema(closes, 21)
    ema50 = _ema(closes, 50)
    ema100 = _ema(closes, 100)
    atrs = _atr(bars_4h[:eval_end], 14)
    rsis = _rsi(closes, 14)
    flows = _flow_per_bar(bars_4h[:eval_end])
    fee = fee_bps / 10000.0
    use_hmm = mode in ("v3_hmm_rev", "v3_hmm_dip")
    is_dip = mode in ("v3_base_dip", "v3_hmm_dip")

    post_probs: List[float] | None = None
    next_pred: List[float] = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]
    if use_hmm and hmm is not None and scaler is not None:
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
    trade_base_eq = equity
    qty_total = 0.0
    remaining_frac = 0.0
    realized_pnl_frac = 0.0
    stage1_done = False
    entry_px = 0.0
    entry_idx = -1
    stop_px = 0.0
    tp1_px = 0.0
    tp2_px = 0.0
    peak_px = 0.0
    cooldown_until = -1

    pending_action: str | None = None  # "enter" | "partial_tp" | "exit"
    pending_size = 0.0
    pending_stop = 0.0
    pending_tp1 = 0.0
    pending_tp2 = 0.0
    pending_reason = ""

    for i in range(eval_start, eval_end):
        fill_px = opens[i] if opens[i] > 0 else closes[i]

        # 1. Execute queued decision at bar i open.
        if pending_action == "exit" and in_pos:
            eff_exit = fill_px * (1.0 - fee)
            leg_ret = (eff_exit / entry_px) - 1.0
            part_pnl = qty_total * remaining_frac * leg_ret
            equity += trade_base_eq * part_pnl
            total_trade_ret = realized_pnl_frac + part_pnl
            trade_rets.append(total_trade_ret)
            trades_log.append({
                "entry_idx": entry_idx,
                "exit_idx": i,
                "size": round(qty_total, 3),
                "ret_pct": round(total_trade_ret * 100.0, 3),
                "stage1_hit": stage1_done,
                "reason": pending_reason,
            })
            if pending_reason in ("stop", "risk_exit"):
                cooldown_until = i + cooldown_bars
            in_pos = False
            pending_action = None
        elif pending_action == "partial_tp" and in_pos and not stage1_done:
            eff_exit = fill_px * (1.0 - fee)
            leg1_ret = (eff_exit / entry_px) - 1.0
            part_pnl = qty_total * tp1_frac * leg1_ret
            equity += trade_base_eq * part_pnl
            realized_pnl_frac += part_pnl
            remaining_frac = max(0.0, 1.0 - tp1_frac)
            stage1_done = True
            # Move remaining runner stop to breakeven (covering round-trip fees).
            stop_px = max(stop_px, entry_px * (1.0 + 2.5 * fee))
            pending_action = None
        elif pending_action == "enter" and not in_pos:
            in_pos = True
            trade_base_eq = equity
            qty_total = pending_size
            remaining_frac = 1.0
            realized_pnl_frac = 0.0
            stage1_done = False
            entry_px = fill_px * (1.0 + fee)
            entry_idx = i
            peak_px = fill_px
            stop_px = pending_stop
            tp1_px = pending_tp1
            tp2_px = pending_tp2
            pending_action = None

        # 2. Update causal HMM belief.
        if use_hmm and hmm is not None and scaler is not None and features_4h[i] is not None:
            post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(features_4h[i]), temp=temp)

        # 3. Mark-to-market equity.
        c = closes[i]
        if in_pos:
            if c > peak_px:
                peak_px = c
            mtm_pnl = trade_base_eq * qty_total * remaining_frac * (((c * (1.0 - fee)) / entry_px) - 1.0)
            eq_curve.append(equity + mtm_pnl)
        else:
            eq_curve.append(equity)

        if i >= eval_end - 1 or i < 20:
            continue

        cur_atr = max(atrs[i], c * 0.004)
        held = i - entry_idx

        # 4. Queue next-bar action strictly using info <= i.
        if in_pos:
            hit_stop = c <= stop_px
            hit_risk = (
                use_hmm
                and post_probs is not None
                and (post_probs[STATE_HIGH_RISK] >= risk_exit_thresh or next_pred[STATE_HIGH_RISK] >= risk_exit_thresh)
            )
            hit_time = held >= max_hold
            if hit_stop or hit_risk or hit_time:
                pending_action = "exit"
                pending_reason = "stop" if hit_stop else ("risk_exit" if hit_risk else "time_stop")
            elif not stage1_done:
                hit_tp1 = c >= tp1_px or ((not is_dip) and c >= ema21[i] and c > entry_px * (1.0 + 2.2 * fee))
                if hit_tp1:
                    pending_action = "partial_tp"
                    pending_reason = "tp1"
            else:
                hit_tp2 = c >= tp2_px
                hit_trail = c <= peak_px * (1.0 - 0.025)
                if hit_tp2 or hit_trail:
                    pending_action = "exit"
                    pending_reason = "tp2" if hit_tp2 else "runner_trail"
        elif i >= cooldown_until:
            prev_c = closes[i - 1]
            if is_dip:
                macro_ok = ema20[i] > ema50[i] or (use_hmm and post_probs is not None and post_probs[STATE_TREND_UP] >= 0.45)
                pullback_ok = lows[i] <= ema21[i] or rsis[i] < 48.0
                turn_ok = c > opens[i] and flows[i] >= -0.05
                entry_sig = macro_ok and pullback_ok and turn_ok
            else:
                oversold = rsis[i] < rsi_entry or c < ema21[i] - dip_atr * cur_atr
                bounce_ok = (c > opens[i] or c > prev_c) and flows[i] > -0.15
                no_freefall = c >= ema100[i] * 0.88
                entry_sig = oversold and bounce_ok and no_freefall

            if entry_sig:
                if not use_hmm:
                    pending_action = "enter"
                    pending_size = 1.0
                    pending_stop = c - stop_atr * cur_atr
                    pending_tp1 = c + tp1_atr * cur_atr
                    pending_tp2 = c + tp2_atr * cur_atr
                elif post_probs is not None:
                    p_risk = post_probs[STATE_HIGH_RISK]
                    p_risk_nxt = next_pred[STATE_HIGH_RISK]
                    if p_risk < risk_entry_cap and p_risk_nxt < risk_entry_cap + 0.05:
                        pending_action = "enter"
                        pending_size = _clamp(0.45 + 0.55 * (1.0 - p_risk) - 0.50 * p_risk, 0.35, 1.0)
                        pending_stop = c - stop_atr * cur_atr
                        pending_tp1 = c + tp1_atr * cur_atr
                        pending_tp2 = c + tp2_atr * cur_atr

    if in_pos:
        eff_exit = closes[eval_end - 1] * (1.0 - fee)
        leg_ret = (eff_exit / entry_px) - 1.0
        part_pnl = qty_total * remaining_frac * leg_ret
        equity += trade_base_eq * part_pnl
        total_trade_ret = realized_pnl_frac + part_pnl
        trade_rets.append(total_trade_ret)
        trades_log.append({
            "entry_idx": entry_idx,
            "exit_idx": eval_end - 1,
            "size": round(qty_total, 3),
            "ret_pct": round(total_trade_ret * 100.0, 3),
            "stage1_hit": stage1_done,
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


def _select_best_train_params(
    bars_4h: Sequence[Dict[str, Any]],
    features_4h: Sequence[List[float] | None],
    hmm: GaussianHMM3,
    scaler: StandardScaler,
    train_start: int,
    train_end: int,
    fee_bps: float,
    temp: float,
) -> Dict[str, float]:
    """Strictly in-sample selection favoring >=68% win rate with positive expectancy."""
    candidates = [
        {"rsi_entry": r, "tp1_atr": tp1, "stop_atr": st, "risk_entry_cap": 0.30}
        for r in (34.0, 38.0, 42.0)
        for tp1 in (0.95, 1.20)
        for st in (2.20, 2.60)
    ]
    best_cfg = {"rsi_entry": 38.0, "tp1_atr": 1.15, "stop_atr": 2.40, "risk_entry_cap": 0.30}
    best_tier = -1
    best_score = -1e9

    for cfg in candidates:
        seg = _run_v3_4h_segment(
            bars_4h=bars_4h,
            features_4h=features_4h,
            hmm=hmm,
            scaler=scaler,
            eval_start=train_start,
            eval_end=train_end,
            mode="v3_hmm_rev",
            fee_bps=fee_bps,
            temp=temp,
            rsi_entry=cfg["rsi_entry"],
            tp1_atr=cfg["tp1_atr"],
            stop_atr=cfg["stop_atr"],
            risk_entry_cap=cfg["risk_entry_cap"],
            filter_warmup_4h=24,
        )
        m = _compute_v3_metrics(seg["equity_curve"], seg["trade_returns"], train_end - train_start, 0.0, 6.0 * 365.0)
        wr = m["win_rate_pct"]
        ret = m["total_return_pct"]
        dd = m["max_drawdown_pct"]
        pf = m["profit_factor"]
        trades = m["trades"]

        if trades >= 3 and wr >= 68.0 and pf >= 1.0:
            tier = 2
            score = ret - 0.35 * dd + 0.15 * wr
        elif trades >= 2 and pf >= 1.0:
            tier = 1
            score = wr + 0.5 * ret - 0.25 * dd
        else:
            tier = 0
            score = ret - 0.5 * dd + 0.05 * wr

        if (tier > best_tier) or (tier == best_tier and score > best_score):
            best_tier = tier
            best_score = score
            best_cfg = cfg
    return best_cfg


@dataclass
class WalkForwardV3Result:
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
    avg_win_pct: float
    avg_loss_pct: float
    payoff_ratio: float
    positive_fold_ratio: float
    fold_returns_pct: List[float]
    fold_details: List[Dict[str, Any]]
    latest_post_probs: List[float] | None
    latest_next_probs: List[float] | None


def run_v3_4h_walk_forward(
    bars_4h: Sequence[Dict[str, Any]],
    mode: str = "v3_hmm_rev",
    train_bars_4h: int = 360,
    test_bars_4h: int = 180,
    fee_bps: float = 10.0,
    temp: float = 2.0,
    rsi_entry: float = 38.0,
    dip_atr: float = 1.25,
    tp1_atr: float = 1.15,
    tp2_atr: float = 2.40,
    tp1_frac: float = 0.65,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.30,
    risk_exit_thresh: float = 0.58,
    max_hold: int = 20,
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]] | None = None,
) -> WalkForwardV3Result:
    features_4h = extract_asymmetric_4h_features(bars_4h)
    use_hmm = mode in ("v3_hmm_rev", "v3_hmm_dip", "v3_hmm_wf_opt")

    if prefit_folds is not None and use_hmm:
        fold_iter = [(fs, fe, sc, hm) for (fs, fe, sc, hm) in prefit_folds]
    elif use_hmm:
        fold_iter = fit_v2_4h_folds(bars_4h, train_bars_4h=train_bars_4h, test_bars_4h=test_bars_4h)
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

        f_rsi, f_tp1, f_stop, f_rcap = rsi_entry, tp1_atr, stop_atr, risk_entry_cap
        run_mode = mode
        if mode == "v3_hmm_wf_opt":
            assert hm is not None and sc is not None
            tr_start = max(36, fs - train_bars_4h)
            picked = _select_best_train_params(
                bars_4h, features_4h, hm, sc, tr_start, fs, fee_bps=fee_bps, temp=temp
            )
            f_rsi = picked["rsi_entry"]
            f_tp1 = picked["tp1_atr"]
            f_stop = picked["stop_atr"]
            f_rcap = picked["risk_entry_cap"]
            run_mode = "v3_hmm_rev"

        seg = _run_v3_4h_segment(
            bars_4h=bars_4h,
            features_4h=features_4h,
            hmm=hm,
            scaler=sc,
            eval_start=fs,
            eval_end=fe,
            mode=run_mode,
            fee_bps=fee_bps,
            temp=temp,
            rsi_entry=f_rsi,
            dip_atr=dip_atr,
            tp1_atr=f_tp1,
            tp2_atr=tp2_atr,
            tp1_frac=tp1_frac,
            stop_atr=f_stop,
            risk_entry_cap=f_rcap,
            risk_exit_thresh=risk_exit_thresh,
            max_hold=max_hold,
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
    m = _compute_v3_metrics(agg_curve, all_trades, len(agg_curve) - 1, bh_total, periods_per_year=6.0 * 365.0)
    pos_ratio = (sum(1 for r in fold_rets if r > 0) / len(fold_rets)) if fold_rets else 0.0
    return WalkForwardV3Result(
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
        avg_win_pct=m["avg_win_pct"],
        avg_loss_pct=m["avg_loss_pct"],
        payoff_ratio=m["payoff_ratio"],
        positive_fold_ratio=round(pos_ratio, 3),
        fold_returns_pct=fold_rets,
        fold_details=fold_details,
        latest_post_probs=last_post,
        latest_next_probs=last_pred,
    )


def run_v3_mtf_walk_forward(
    bars_30m: Sequence[Dict[str, Any]],
    mode: str = "v3_hmm_rev",
    train_bars_30m: int = 2880,
    test_bars_30m: int = 960,
    fee_bps: float = 10.0,
    temp: float = 2.0,
    rsi_entry: float = 38.0,
    tp1_atr: float = 1.15,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.30,
    risk_exit_thresh: float = 0.58,
) -> WalkForwardV3Result:
    """Test V3 4H regime + 30m RSI bounce entry with staged TP on 365d 30m bars."""
    bars_4h, closed_map = resample_30m_to_4h_causal(bars_30m)
    feats_4h = extract_asymmetric_4h_features(bars_4h)
    prefit = fit_v2_mtf_folds(bars_30m, bars_4h, feats_4h, train_bars_30m=train_bars_30m, test_bars_30m=test_bars_30m)

    closes_30m = [float(b["close"]) for b in bars_30m]
    opens_30m = [float(b["open"]) for b in bars_30m]
    rsis_30m = _rsi(closes_30m, 14)
    ema21_30m = _ema(closes_30m, 21)
    flows_30m = _flow_per_bar(bars_30m)
    atrs_4h = _atr(bars_4h, 14)
    fee = fee_bps / 10000.0

    eq = 1.0
    agg_curve: List[float] = [eq]
    all_trades: List[float] = []
    fold_rets: List[float] = []
    fold_details: List[Dict[str, Any]] = []
    oos_start_px = None
    oos_end_px = float(bars_30m[-1]["close"])
    last_post = None
    last_pred = None

    for fold_idx, (fs, fe, sc, hm) in enumerate(prefit):
        if oos_start_px is None:
            oos_start_px = float(bars_30m[fs]["open"] or bars_30m[fs]["close"])
        oos_end_px = float(bars_30m[fe - 1]["close"])
        last_4h = closed_map[fs - 1]
        post_probs: List[float] | None = None
        next_pred = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]
        if last_4h >= 12:
            for j in range(max(12, last_4h - 35), last_4h + 1):
                if feats_4h[j] is not None:
                    post_probs, next_pred = hm.filter_step(post_probs, sc.transform_one(feats_4h[j]), temp=temp)

        base_eq = eq
        seg_curve = [eq]
        seg_trades: List[float] = []
        in_pos = False
        trade_base = eq
        qty_total = 0.0
        rem_frac = 0.0
        realized = 0.0
        s1_done = False
        entry_px = 0.0
        entry_idx = -1
        stop_px = 0.0
        tp1_px = 0.0
        tp2_px = 0.0
        peak_px = 0.0
        cooldown_until = -1
        pend: str | None = None
        p_size = 0.0
        p_stop = 0.0
        p_tp1 = 0.0
        p_tp2 = 0.0
        p_reason = ""

        for i in range(fs, fe):
            fill = opens_30m[i] if opens_30m[i] > 0 else closes_30m[i]
            if pend == "exit" and in_pos:
                part = qty_total * rem_frac * ((fill * (1.0 - fee) / entry_px) - 1.0)
                eq += trade_base * part
                seg_trades.append(realized + part)
                if p_reason in ("stop", "risk_exit"):
                    cooldown_until = i + 8
                in_pos = False
                pend = None
            elif pend == "partial_tp" and in_pos and not s1_done:
                part = qty_total * 0.65 * ((fill * (1.0 - fee) / entry_px) - 1.0)
                eq += trade_base * part
                realized += part
                rem_frac = 0.35
                s1_done = True
                stop_px = max(stop_px, entry_px * (1.0 + 2.5 * fee))
                pend = None
            elif pend == "enter" and not in_pos:
                in_pos = True
                trade_base = eq
                qty_total = p_size
                rem_frac = 1.0
                realized = 0.0
                s1_done = False
                entry_px = fill * (1.0 + fee)
                entry_idx = i
                peak_px = fill
                stop_px = p_stop
                tp1_px = p_tp1
                tp2_px = p_tp2
                pend = None

            c4 = closed_map[i]
            if c4 > last_4h:
                for j in range(max(last_4h + 1, 12), c4 + 1):
                    if feats_4h[j] is not None:
                        post_probs, next_pred = hm.filter_step(post_probs, sc.transform_one(feats_4h[j]), temp=temp)
                last_4h = c4

            c = closes_30m[i]
            if in_pos:
                if c > peak_px:
                    peak_px = c
                mtm = trade_base * qty_total * rem_frac * ((c * (1.0 - fee) / entry_px) - 1.0)
                seg_curve.append(eq + mtm)
            else:
                seg_curve.append(eq)

            if i >= fe - 1 or c4 < 14:
                continue
            atr4 = max(atrs_4h[c4], c * 0.004)
            if in_pos:
                hit_stop = c <= stop_px
                hit_risk = post_probs is not None and (post_probs[STATE_HIGH_RISK] >= risk_exit_thresh or next_pred[STATE_HIGH_RISK] >= risk_exit_thresh)
                if hit_stop or hit_risk or (i - entry_idx) >= 160:
                    pend = "exit"
                    p_reason = "stop" if hit_stop else ("risk_exit" if hit_risk else "time_stop")
                elif not s1_done and (c >= tp1_px or (c >= ema21_30m[i] and c > entry_px * (1.0 + 2.2 * fee))):
                    pend = "partial_tp"
                elif s1_done and (c >= tp2_px or c <= peak_px * 0.975):
                    pend = "exit"
                    p_reason = "tp2" if c >= tp2_px else "runner_trail"
            elif i >= cooldown_until and post_probs is not None:
                p_risk = post_probs[STATE_HIGH_RISK]
                if (
                    p_risk < risk_entry_cap
                    and rsis_30m[i] < rsi_entry - 4.0
                    and c > opens_30m[i]
                    and flows_30m[i] > 0.0
                ):
                    pend = "enter"
                    p_size = _clamp(0.45 + 0.55 * (1.0 - p_risk) - 0.50 * p_risk, 0.35, 1.0)
                    p_stop = c - stop_atr * atr4
                    p_tp1 = c + tp1_atr * atr4
                    p_tp2 = c + 2.4 * atr4

        if in_pos:
            part = qty_total * rem_frac * ((closes_30m[fe - 1] * (1.0 - fee) / entry_px) - 1.0)
            eq += trade_base * part
            seg_trades.append(realized + part)
            seg_curve[-1] = eq

        fold_ret = (eq / max(base_eq, 1e-12) - 1.0) * 100.0
        fold_bh = (closes_30m[fe - 1] / max(opens_30m[fs] or closes_30m[fs], 1e-12) - 1.0) * 100.0
        agg_curve.extend(seg_curve[1:])
        all_trades.extend(seg_trades)
        fold_rets.append(round(fold_ret, 2))
        fold_details.append({
            "fold": fold_idx + 1,
            "start_ms": int(bars_30m[fs]["open_time_ms"]),
            "end_ms": int(bars_30m[fe - 1]["close_time_ms"]),
            "return_pct": round(fold_ret, 2),
            "buy_hold_pct": round(fold_bh, 2),
            "trades": len(seg_trades),
        })
        last_post = post_probs
        last_pred = next_pred

    bh_total = ((oos_end_px / max(oos_start_px or 1.0, 1e-12)) - 1.0) * 100.0 if oos_start_px else 0.0
    m = _compute_v3_metrics(agg_curve, all_trades, len(agg_curve) - 1, bh_total, periods_per_year=48.0 * 365.0)
    pos_ratio = (sum(1 for r in fold_rets if r > 0) / len(fold_rets)) if fold_rets else 0.0
    return WalkForwardV3Result(
        mode=f"{mode}_mtf",
        folds=len(fold_rets),
        total_return_pct=m["total_return_pct"],
        buy_hold_pct=m["buy_hold_pct"],
        max_drawdown_pct=m["max_drawdown_pct"],
        calmar=m["calmar"],
        sharpe=m["sharpe"],
        trades=m["trades"],
        win_rate_pct=m["win_rate_pct"],
        profit_factor=m["profit_factor"],
        avg_win_pct=m["avg_win_pct"],
        avg_loss_pct=m["avg_loss_pct"],
        payoff_ratio=m["payoff_ratio"],
        positive_fold_ratio=round(pos_ratio, 3),
        fold_returns_pct=fold_rets,
        fold_details=fold_details,
        latest_post_probs=last_post,
        latest_next_probs=last_pred,
    )


def check_v3_plateau(
    bars_4h: Sequence[Dict[str, Any]],
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]],
    mode: str = "v3_hmm_rev",
    base_tp1: float = 1.15,
    base_stop: float = 2.40,
    base_risk_cap: float = 0.30,
    fee_bps: float = 10.0,
) -> Dict[str, Any]:
    """Perturb tp1_atr, stop_atr, and risk_entry_cap by +-15% to verify WR & return stability."""
    variants = [
        ("base", base_tp1, base_stop, base_risk_cap),
        ("tp1_low", round(base_tp1 * 0.85, 3), base_stop, base_risk_cap),
        ("tp1_high", round(base_tp1 * 1.15, 3), base_stop, base_risk_cap),
        ("stop_tight", base_tp1, round(base_stop * 0.85, 3), base_risk_cap),
        ("stop_wide", base_tp1, round(min(2.80, base_stop * 1.15), 3), base_risk_cap),
        ("risk_tight", base_tp1, base_stop, round(base_risk_cap * 0.85, 3)),
        ("risk_wide", base_tp1, base_stop, round(base_risk_cap * 1.15, 3)),
    ]
    rows: List[Dict[str, Any]] = []
    pos_cnt = 0
    wr70_cnt = 0
    for tag, tp1, st, rc in variants:
        wf = run_v3_4h_walk_forward(
            bars_4h,
            mode=mode,
            tp1_atr=tp1,
            stop_atr=st,
            risk_entry_cap=rc,
            fee_bps=fee_bps,
            prefit_folds=prefit_folds,
        )
        if wf.total_return_pct > 0:
            pos_cnt += 1
        if wf.win_rate_pct >= 70.0:
            wr70_cnt += 1
        rows.append({
            "variant": tag,
            "tp1_atr": tp1,
            "stop_atr": st,
            "risk_entry_cap": rc,
            "total_return_pct": wf.total_return_pct,
            "max_drawdown_pct": wf.max_drawdown_pct,
            "win_rate_pct": wf.win_rate_pct,
            "profit_factor": wf.profit_factor,
            "trades": wf.trades,
        })
    return {
        "neighbors": len(rows),
        "positive_ratio": round(pos_cnt / len(rows), 3),
        "wr70_ratio": round(wr70_cnt / len(rows), 3),
        "min_wr_pct": round(min(r["win_rate_pct"] for r in rows), 1),
        "max_wr_pct": round(max(r["win_rate_pct"] for r in rows), 1),
        "min_return_pct": round(min(r["total_return_pct"] for r in rows), 2),
        "max_return_pct": round(max(r["total_return_pct"] for r in rows), 2),
        "plateau_passed": (pos_cnt / len(rows) >= 0.70 and wr70_cnt / len(rows) >= 0.70),
        "rows": rows,
    }
