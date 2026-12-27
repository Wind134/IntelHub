"""Strict next-bar-open backtester for OOS LightGBM probabilities with fees & staged TP."""

from __future__ import annotations

import math
from typing import Any, Dict, List, Sequence

import numpy as np
import pandas as pd

DEFAULT_FEE_PER_SIDE = 0.0008
DEFAULT_SLIP_PER_SIDE = 0.0003


def _compute_metrics(
    equity_curve: Sequence[float],
    trade_returns: Sequence[float],
    buy_hold_pct: float,
    bars_count: int,
    periods_per_year: float = 2190.0,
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

    sharpe = 0.0
    if len(step_rets) > 10:
        mu = float(np.mean(step_rets))
        sd = float(np.std(step_rets))
        if sd > 1e-12:
            sharpe = (mu / sd) * math.sqrt(periods_per_year)

    ann_ret = ((equity_curve[-1] / max(equity_curve[0], 1e-12)) ** (periods_per_year / max(bars_count, 1)) - 1.0) * 100.0
    calmar = ann_ret / max(max_dd, 0.5) if max_dd > 0 else 0.0

    wins = [r for r in trade_returns if r > 0]
    losses = [r for r in trade_returns if r <= 0]
    gross_win = sum(wins)
    gross_loss = abs(sum(losses))
    pf = gross_win / gross_loss if gross_loss > 1e-12 else (9.99 if gross_win > 0 else 0.0)
    wr = (len(wins) / len(trade_returns) * 100.0) if trade_returns else 0.0

    return {
        "total_return_pct": round(total_ret, 2),
        "buy_hold_pct": round(buy_hold_pct, 2),
        "max_drawdown_pct": round(max_dd, 2),
        "calmar": round(calmar, 2),
        "sharpe": round(sharpe, 2),
        "trades": len(trade_returns),
        "win_rate_pct": round(wr, 2),
        "profit_factor": round(min(pf, 9.99), 2),
        "bars": bars_count,
    }


def backtest_coin_oos(
    coin_df: pd.DataFrame,
    mode: str = "lgbm_fng_guard",
    prob_threshold: float | None = None,
    fee_per_side: float = DEFAULT_FEE_PER_SIDE,
    slip_per_side: float = DEFAULT_SLIP_PER_SIDE,
    eval_start_ms: int | None = None,
    max_hold_bars: int = 18,
    tp_atr: float = 1.8,
    sl_atr: float = 1.8,
    trail_atr: float = 2.0,
) -> Dict[str, Any]:
    """Simulate long-only next-bar-open trading on OOS probability predictions for one coin."""
    sub = coin_df.sort_values("open_time_ms").reset_index(drop=True)
    if eval_start_ms is not None:
        sub = sub[sub["open_time_ms"] >= eval_start_ms].reset_index(drop=True)
    sub = sub[sub["pred_prob"].notna()].reset_index(drop=True)
    if len(sub) < 5:
        return _compute_metrics([], [], 0.0, len(sub))

    if mode == "lgbm_pure":
        thr = 0.56 if prob_threshold is None else prob_threshold
        use_fng = False
        fng_cap = 101.0
    elif mode == "lgbm_sniper":
        thr = 0.63 if prob_threshold is None else prob_threshold
        use_fng = True
        fng_cap = 72.0
    else:  # lgbm_fng_guard
        thr = 0.56 if prob_threshold is None else prob_threshold
        use_fng = True
        fng_cap = 75.0

    cost_rate = fee_per_side + slip_per_side
    opens = sub["open"].to_numpy(dtype=np.float64)
    highs = sub["high"].to_numpy(dtype=np.float64)
    lows = sub["low"].to_numpy(dtype=np.float64)
    closes = sub["close"].to_numpy(dtype=np.float64)
    atrs = sub["atr14"].to_numpy(dtype=np.float64)
    probs = sub["pred_prob"].to_numpy(dtype=np.float64)
    fng_vals = sub["fng_val"].to_numpy(dtype=np.float64)
    fng_chgs = sub["fng_chg_5d"].to_numpy(dtype=np.float64)

    buy_hold_pct = (closes[-1] / max(closes[0], 1e-12) - 1.0) * 100.0

    cash = 1.0
    units = 0.0
    in_pos = False
    entry_px = 0.0
    entry_cost_total = 0.0
    entry_equity = 1.0
    stop_px = 0.0
    tp1_px = 0.0
    tp1_hit = False
    peak_px = 0.0
    held = 0
    cooldown = 0
    pending_buy = False
    realized_part_cash = 0.0

    equity_curve: List[float] = []
    trade_returns: List[float] = []

    for i in range(len(sub)):
        o, h, l, c = opens[i], highs[i], lows[i], closes[i]
        atr_val = atrs[i] if math.isfinite(atrs[i]) else c * 0.02

        # 1) Execute pending buy at current bar OPEN
        if pending_buy and not in_pos:
            entry_px = o
            entry_equity = cash
            invest = cash / (1.0 + cost_rate)
            units = invest / entry_px
            entry_cost_total = cash - invest
            cash = 0.0
            realized_part_cash = 0.0
            in_pos = True
            tp1_hit = False
            held = 0
            peak_px = o
            sl_dist = max(sl_atr * atr_val, o * 0.025)
            tp_dist = max(tp_atr * atr_val, o * 0.028)
            stop_px = o - sl_dist
            tp1_px = o + tp_dist
            pending_buy = False

        # 2) Manage open position
        if in_pos:
            held += 1
            if h > peak_px:
                peak_px = h

            exit_px: float | None = None
            if l <= stop_px:
                exit_px = min(o, stop_px) if o <= stop_px else stop_px
            else:
                if not tp1_hit and h >= tp1_px:
                    sell_units = units * 0.5
                    proceeds = sell_units * tp1_px * (1.0 - cost_rate)
                    cash += proceeds
                    realized_part_cash += proceeds
                    units -= sell_units
                    tp1_hit = True
                    # Move stop to breakeven (+ round-trip fees buffer)
                    stop_px = max(stop_px, entry_px * (1.0 + 2.0 * cost_rate))

                if tp1_hit:
                    trail_stop = peak_px - max(trail_atr * atr_val, entry_px * 0.02)
                    if trail_stop > stop_px:
                        stop_px = trail_stop

                if held >= max_hold_bars:
                    exit_px = c

            if exit_px is not None:
                proceeds = units * exit_px * (1.0 - cost_rate)
                cash += proceeds
                units = 0.0
                in_pos = False
                net_trade_ret = (cash / max(entry_equity, 1e-12)) - 1.0
                trade_returns.append(net_trade_ret)
                if net_trade_ret < 0:
                    cooldown = 2

        if cooldown > 0 and not in_pos:
            cooldown -= 1

        eq = cash + units * c
        equity_curve.append(eq)

        # 3) Signal at bar CLOSE -> fill next bar OPEN
        if not in_pos and not pending_buy and cooldown == 0 and i < len(sub) - 1:
            p = probs[i]
            blocked = False
            if use_fng:
                fv = fng_vals[i]
                fc = fng_chgs[i]
                if (math.isfinite(fv) and fv >= fng_cap) or (math.isfinite(fc) and fc <= -18.0):
                    blocked = True
            if math.isfinite(p) and p >= thr and not blocked:
                pending_buy = True

    # Mark final open trade cleanly at end of window
    if in_pos:
        cash += units * closes[-1] * (1.0 - cost_rate)
        units = 0.0
        trade_returns.append((cash / max(entry_equity, 1e-12)) - 1.0)
        equity_curve[-1] = cash

    return _compute_metrics(equity_curve, trade_returns, buy_hold_pct, len(sub))
