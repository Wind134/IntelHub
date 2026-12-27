"""V4 two-way, cross-dimensional, online self-learning crypto Markov engine."""

from __future__ import annotations

import math
from dataclasses import dataclass, field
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
)
from markov_hmm_v3 import _compute_v3_metrics, _rsi

EXPERTS = ("long_pullback", "hmm_rev_long", "short_rebound")


def build_cross_asset_context(
    target_symbol: str,
    bars_by_symbol: Dict[str, Sequence[Dict[str, Any]]],
    macro_aligned_by_symbol: Dict[str, Sequence[Dict[str, float] | None]] | None = None,
) -> List[Dict[str, float]]:
    """Build strictly causal cross-asset & macro context aligned to target_symbol's 4H bars."""
    target_bars = bars_by_symbol[target_symbol]
    # Pre-compute causal EMA20, EMA50, and 6-bar (24h) log return per coin keyed by open_time_ms.
    per_coin_map: Dict[str, Dict[int, Tuple[bool, float]]] = {}
    for sym, seq in bars_by_symbol.items():
        closes = [max(float(b["close"]), 1e-12) for b in seq]
        ema20 = _ema(closes, 20)
        ema50 = _ema(closes, 50)
        sym_map: Dict[int, Tuple[bool, float]] = {}
        for i, b in enumerate(seq):
            above = closes[i] >= ema50[i] and ema20[i] >= ema50[i]
            ret6 = math.log(closes[i] / closes[i - 6]) if i >= 6 else 0.0
            sym_map[int(b["open_time_ms"])] = (above, ret6)
        per_coin_map[sym] = sym_map

    btc_map = per_coin_map.get("BTCUSDT", {})
    spy_list = (macro_aligned_by_symbol or {}).get("SPY")
    vix_list = (macro_aligned_by_symbol or {}).get("^VIX")
    dxy_list = (macro_aligned_by_symbol or {}).get("DX-Y.NYB")

    out: List[Dict[str, float]] = []
    last_btc = (False, 0.0)
    last_coin: Dict[str, Tuple[bool, float]] = {s: (False, 0.0) for s in bars_by_symbol}

    for i, b in enumerate(target_bars):
        ts = int(b["open_time_ms"])
        if ts in btc_map:
            last_btc = btc_map[ts]
        above_cnt = 0
        total_cnt = 0
        for sym, smap in per_coin_map.items():
            if ts in smap:
                last_coin[sym] = smap[ts]
            total_cnt += 1
            if last_coin[sym][0]:
                above_cnt += 1

        own_ret6 = last_coin[target_symbol][1]
        btc_above, btc_ret6 = last_btc
        breadth = (above_cnt / total_cnt) if total_cnt > 0 else 0.5
        rel_btc = 0.0 if target_symbol == "BTCUSDT" else (own_ret6 - btc_ret6)

        spy = spy_list[i] if spy_list and i < len(spy_list) and spy_list[i] else None
        vix = vix_list[i] if vix_list and i < len(vix_list) and vix_list[i] else None
        dxy = dxy_list[i] if dxy_list and i < len(dxy_list) and dxy_list[i] else None

        out.append({
            "btc_trend_up": 1.0 if btc_above else 0.0,
            "btc_ret_6": btc_ret6,
            "breadth_up": breadth,
            "rel_strength_btc": rel_btc,
            "macro_spy_5d": spy["ret_5d_pct"] if spy else 0.0,
            "macro_vix": vix["close"] if vix else 18.0,
            "macro_vix_5d": vix["ret_5d_pct"] if vix else 0.0,
            "macro_dxy_5d": dxy["ret_5d_pct"] if dxy else 0.0,
        })
    return out


@dataclass
class OnlineExpertLearner:
    """Interpretable online expert meta-learner with exponential forgetting & shadow auto-unpause."""

    decay: float = 0.80
    shadow_recovery: bool = False
    stats: Dict[str, Dict[str, Any]] = field(
        default_factory=lambda: {
            e: {
                "ewma_wr": 0.55,
                "ewma_ret": 0.0,
                "n": 0.0,
                "shadow_n": 0.0,
                "paused": False,
                "pause_count": 0,
                "unpause_count": 0,
                "shadow_recent": [],
            }
            for e in EXPERTS
        }
    )
    recent_outcomes: List[int] = field(default_factory=list)

    def copy(self) -> "OnlineExpertLearner":
        return OnlineExpertLearner(
            decay=self.decay,
            shadow_recovery=self.shadow_recovery,
            stats={
                k: {**v, "shadow_recent": list(v.get("shadow_recent", []))}
                for k, v in self.stats.items()
            },
            recent_outcomes=list(self.recent_outcomes),
        )

    def _ensure_expert(self, expert_id: str) -> Dict[str, Any]:
        if expert_id not in self.stats:
            self.stats[expert_id] = {
                "ewma_wr": 0.55,
                "ewma_ret": 0.0,
                "n": 0.0,
                "shadow_n": 0.0,
                "paused": False,
                "pause_count": 0,
                "unpause_count": 0,
                "shadow_recent": [],
            }
        return self.stats[expert_id]

    def update(self, expert_id: str, net_ret: float, is_shadow: bool = False) -> None:
        st = self._ensure_expert(expert_id)
        won = 1.0 if net_ret > 0 else 0.0
        if is_shadow:
            st["shadow_n"] += 1.0
            eff_n = st["n"] + st["shadow_n"]
            alpha = max(1.0 - self.decay, 1.0 / max(eff_n, 1.0))
            st["ewma_wr"] = (1.0 - alpha) * st["ewma_wr"] + alpha * won
            st["ewma_ret"] = (1.0 - alpha) * st["ewma_ret"] + alpha * net_ret
            rec = st["shadow_recent"]
            rec.append(1 if net_ret > 0 else 0)
            if len(rec) > 3:
                st["shadow_recent"] = rec[-3:]
                rec = st["shadow_recent"]
            if self.shadow_recovery and st["paused"]:
                recovered = st["ewma_wr"] >= 0.48 or (
                    len(rec) >= 2 and sum(rec[-3:]) >= 2 and st["ewma_ret"] >= -0.002
                )
                if recovered:
                    st["paused"] = False
                    st["unpause_count"] += 1
                    st["shadow_recent"] = []
                    st["ewma_wr"] = max(st["ewma_wr"], 0.48)
            return

        st["n"] += 1.0
        alpha = max(1.0 - self.decay, 1.0 / max(st["n"], 1.0))
        st["ewma_wr"] = (1.0 - alpha) * st["ewma_wr"] + alpha * won
        st["ewma_ret"] = (1.0 - alpha) * st["ewma_ret"] + alpha * net_ret
        self.recent_outcomes.append(1 if net_ret > 0 else 0)
        if len(self.recent_outcomes) > 8:
            self.recent_outcomes = self.recent_outcomes[-8:]
        if (
            self.shadow_recovery
            and not st["paused"]
            and st["n"] >= 4.0
            and st["ewma_wr"] < 0.35
            and st["ewma_ret"] < -0.005
        ):
            st["paused"] = True
            st["pause_count"] += 1
            st["shadow_recent"] = []

    def weight_for(self, expert_id: str) -> float:
        st = self.stats.get(expert_id)
        if not st or st["n"] < 2.0:
            return 1.0
        # Exponential tilting around 50% baseline win rate and realized return sign.
        score = (st["ewma_wr"] - 0.50) * 1.8 + st["ewma_ret"] * 12.0
        return _clamp(math.exp(score), 0.25, 1.45)

    def is_expert_paused(self, expert_id: str) -> bool:
        st = self.stats.get(expert_id)
        if not st:
            return False
        if self.shadow_recovery:
            return bool(st["paused"])
        if st["n"] < 4.0:
            return False
        return st["ewma_wr"] < 0.35 and st["ewma_ret"] < -0.005

    def calibration_scale(self) -> float:
        if len(self.recent_outcomes) < 4:
            return 1.0
        wr = sum(self.recent_outcomes) / len(self.recent_outcomes)
        return 0.55 if wr < 0.45 else 1.0

    def snapshot(self) -> Dict[str, Any]:
        return {
            e: {
                "weight": round(self.weight_for(e), 3),
                "ewma_wr_pct": round(self.stats[e]["ewma_wr"] * 100.0, 1),
                "ewma_ret_pct": round(self.stats[e]["ewma_ret"] * 100.0, 2),
                "trades": int(self.stats[e]["n"]),
                "shadow_trades": int(self.stats[e]["shadow_n"]),
                "paused": self.is_expert_paused(e),
                "pause_count": int(self.stats[e]["pause_count"]),
                "unpause_count": int(self.stats[e]["unpause_count"]),
            }
            for e in EXPERTS
        }


def _passes_cross_filter(side: int, is_btc: bool, ctx: Dict[str, float]) -> bool:
    btc_ret6 = ctx["btc_ret_6"]
    breadth = ctx["breadth_up"]
    rel_btc = ctx["rel_strength_btc"]
    vix = ctx["macro_vix"]
    vix_5d = ctx["macro_vix_5d"]
    dxy_5d = ctx["macro_dxy_5d"]
    spy_5d = ctx["macro_spy_5d"]

    if side > 0:
        if btc_ret6 < -0.04:
            return False
        if vix >= 28.0 or vix_5d >= 20.0:
            return False
        if dxy_5d >= 1.8:
            return False
        if (not is_btc) and breadth < 0.33:
            return False
        return True
    else:
        if btc_ret6 > 0.03:
            return False
        if (not is_btc) and breadth > 0.67 and rel_btc > 0.01:
            return False
        if vix < 15.0 and vix_5d < -10.0 and spy_5d > 2.0:
            return False
        return True


def _run_v4_4h_segment(
    target_symbol: str,
    bars_4h: Sequence[Dict[str, Any]],
    features_4h: Sequence[List[float] | None],
    context_4h: Sequence[Dict[str, float]],
    hmm: GaussianHMM3,
    scaler: StandardScaler,
    eval_start: int,
    eval_end: int,
    mode: str = "v4_twoway_cross_selflearn",
    fee_long_bps: float = 10.0,
    fee_short_bps: float = 12.0,
    temp: float = 2.0,
    tp1_atr: float = 1.05,
    tp2_atr: float = 2.20,
    tp1_frac: float = 0.65,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.32,
    risk_exit_thresh: float = 0.58,
    max_hold: int = 18,
    cooldown_bars: int = 2,
    filter_warmup_4h: int = 36,
    initial_equity: float = 1.0,
    learner: OnlineExpertLearner | None = None,
) -> Dict[str, Any]:
    closes = [float(b["close"]) for b in bars_4h[:eval_end]]
    opens = [float(b["open"]) for b in bars_4h[:eval_end]]
    highs = [float(b["high"]) for b in bars_4h[:eval_end]]
    lows = [float(b["low"]) for b in bars_4h[:eval_end]]
    ema20 = _ema(closes, 20)
    ema21 = _ema(closes, 21)
    ema50 = _ema(closes, 50)
    ema100 = _ema(closes, 100)
    atrs = _atr(bars_4h[:eval_end], 14)
    rsis = _rsi(closes, 14)
    flows = _flow_per_bar(bars_4h[:eval_end])

    fee_long = fee_long_bps / 10000.0
    fee_short = fee_short_bps / 10000.0
    is_btc = target_symbol.upper() == "BTCUSDT"

    allow_short = mode in (
        "v4_twoway",
        "v4_twoway_cross",
        "v4_twoway_cross_selflearn",
        "v4_twoway_cross_selflearn_shadow",
    )
    use_cross = mode in (
        "v4_twoway_cross",
        "v4_twoway_cross_selflearn",
        "v4_twoway_cross_selflearn_shadow",
    )
    use_learn = mode in (
        "v4_long_selflearn_shadow",
        "v4_twoway_cross_selflearn",
        "v4_twoway_cross_selflearn_shadow",
    ) and learner is not None
    use_shadow = use_learn and learner is not None and learner.shadow_recovery
    shadow_books: Dict[str, Dict[str, Any]] = {}

    post_probs: List[float] | None = None
    next_pred: List[float] = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]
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
    pos_side = 1  # +1 long, -1 short
    pos_expert = ""
    pos_fee = fee_long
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
    best_px = 0.0  # max price for long, min price for short
    cooldown_until = -1

    pend_action: str | None = None
    pend_side = 1
    pend_expert = ""
    pend_size = 0.0
    pend_stop = 0.0
    pend_tp1 = 0.0
    pend_tp2 = 0.0
    pend_reason = ""

    def _leg_ret(fill_px: float, side: int, e_px: float, fee: float) -> float:
        if side > 0:
            eff_exit = fill_px * (1.0 - fee)
            return (eff_exit / e_px) - 1.0
        eff_exit = fill_px * (1.0 + fee)
        return (e_px - eff_exit) / e_px

    for i in range(eval_start, eval_end):
        fill_px = opens[i] if opens[i] > 0 else closes[i]

        if pend_action == "exit" and in_pos:
            part_pnl = qty_total * remaining_frac * _leg_ret(fill_px, pos_side, entry_px, pos_fee)
            equity += trade_base_eq * part_pnl
            total_trade_ret = realized_pnl_frac + part_pnl
            trade_rets.append(total_trade_ret)
            trades_log.append({
                "entry_idx": entry_idx,
                "exit_idx": i,
                "side": "LONG" if pos_side > 0 else "SHORT",
                "expert": pos_expert,
                "size": round(qty_total, 3),
                "ret_pct": round(total_trade_ret * 100.0, 3),
                "stage1_hit": stage1_done,
                "reason": pend_reason,
            })
            if use_learn and learner is not None:
                learner.update(pos_expert, total_trade_ret)
            if pend_reason in ("stop", "risk_exit"):
                cooldown_until = i + cooldown_bars
            in_pos = False
            pend_action = None
        elif pend_action == "partial_tp" and in_pos and not stage1_done:
            part_pnl = qty_total * tp1_frac * _leg_ret(fill_px, pos_side, entry_px, pos_fee)
            equity += trade_base_eq * part_pnl
            realized_pnl_frac += part_pnl
            remaining_frac = max(0.0, 1.0 - tp1_frac)
            stage1_done = True
            if pos_side > 0:
                stop_px = max(stop_px, entry_px * (1.0 + 2.5 * pos_fee))
            else:
                stop_px = min(stop_px, entry_px * (1.0 - 2.5 * pos_fee))
            pend_action = None
        elif pend_action == "enter" and not in_pos:
            in_pos = True
            pos_side = pend_side
            pos_expert = pend_expert
            pos_fee = fee_long if pos_side > 0 else fee_short
            trade_base_eq = equity
            qty_total = pend_size
            remaining_frac = 1.0
            realized_pnl_frac = 0.0
            stage1_done = False
            entry_px = fill_px * (1.0 + pos_fee) if pos_side > 0 else fill_px * (1.0 - pos_fee)
            entry_idx = i
            best_px = fill_px
            stop_px = pend_stop
            tp1_px = pend_tp1
            tp2_px = pend_tp2
            pend_action = None

        if features_4h[i] is not None:
            post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(features_4h[i]), temp=temp)

        # Advance virtual shadow positions for paused experts (strictly isolated from real equity).
        if use_shadow and learner is not None and shadow_books:
            for exp_id in list(shadow_books.keys()):
                sb = shadow_books[exp_id]
                sp = sb["pend"]
                if sp == "exit" and sb["open"]:
                    part_pnl = sb["rem_frac"] * _leg_ret(fill_px, sb["side"], sb["entry_px"], sb["fee"])
                    learner.update(exp_id, sb["realized"] + part_pnl, is_shadow=True)
                    del shadow_books[exp_id]
                    continue
                if sp == "partial_tp" and sb["open"] and not sb["stage1"]:
                    part_pnl = tp1_frac * _leg_ret(fill_px, sb["side"], sb["entry_px"], sb["fee"])
                    sb["realized"] += part_pnl
                    sb["rem_frac"] = max(0.0, 1.0 - tp1_frac)
                    sb["stage1"] = True
                    sb["stop_px"] = (
                        max(sb["stop_px"], sb["entry_px"] * (1.0 + 2.5 * sb["fee"]))
                        if sb["side"] > 0
                        else min(sb["stop_px"], sb["entry_px"] * (1.0 - 2.5 * sb["fee"]))
                    )
                    sb["pend"] = None
                elif sp == "enter" and not sb["open"]:
                    s_fee = fee_long if sb["side"] > 0 else fee_short
                    sb["open"] = True
                    sb["fee"] = s_fee
                    sb["entry_px"] = fill_px * (1.0 + s_fee) if sb["side"] > 0 else fill_px * (1.0 - s_fee)
                    sb["entry_idx"] = i
                    sb["best_px"] = fill_px
                    sb["pend"] = None

                if sb["open"] and i < eval_end - 1 and post_probs is not None:
                    sc_px = closes[i]
                    sb["best_px"] = max(sb["best_px"], sc_px) if sb["side"] > 0 else min(sb["best_px"], sc_px)
                    s_held = i - sb["entry_idx"]
                    if sb["side"] > 0:
                        s_stop = sc_px <= sb["stop_px"]
                        s_risk = post_probs[STATE_HIGH_RISK] >= risk_exit_thresh or next_pred[STATE_HIGH_RISK] >= risk_exit_thresh
                        s_tp1 = sc_px >= sb["tp1_px"] or (exp_id == "hmm_rev_long" and sc_px >= ema21[i] and sc_px > sb["entry_px"] * (1.0 + 2.2 * sb["fee"]))
                        s_tp2 = sc_px >= sb["tp2_px"] or sc_px <= sb["best_px"] * (1.0 - 0.025)
                    else:
                        s_stop = sc_px >= sb["stop_px"]
                        s_risk = post_probs[STATE_TREND_UP] >= risk_exit_thresh and post_probs[STATE_HIGH_RISK] < 0.25
                        s_tp1 = sc_px <= sb["tp1_px"] or (sc_px <= ema21[i] and sc_px < sb["entry_px"] * (1.0 - 2.2 * sb["fee"]))
                        s_tp2 = sc_px <= sb["tp2_px"] or sc_px >= sb["best_px"] * (1.0 + 0.025)
                    if s_stop or s_risk or s_held >= max_hold:
                        sb["pend"] = "exit"
                    elif not sb["stage1"] and s_tp1:
                        sb["pend"] = "partial_tp"
                    elif sb["stage1"] and s_tp2:
                        sb["pend"] = "exit"

        c = closes[i]
        if in_pos:
            best_px = max(best_px, c) if pos_side > 0 else min(best_px, c)
            mtm_pnl = trade_base_eq * qty_total * remaining_frac * _leg_ret(c, pos_side, entry_px, pos_fee)
            eq_curve.append(equity + mtm_pnl)
        else:
            eq_curve.append(equity)

        if i >= eval_end - 1 or i < 20 or post_probs is None:
            continue

        cur_atr = max(atrs[i], c * 0.004)
        held = i - entry_idx

        if in_pos:
            if pos_side > 0:
                hit_stop = c <= stop_px
                hit_risk = post_probs[STATE_HIGH_RISK] >= risk_exit_thresh or next_pred[STATE_HIGH_RISK] >= risk_exit_thresh
                hit_tp1 = c >= tp1_px or (pos_expert == "hmm_rev_long" and c >= ema21[i] and c > entry_px * (1.0 + 2.2 * pos_fee))
                hit_tp2 = c >= tp2_px or c <= best_px * (1.0 - 0.025)
            else:
                hit_stop = c >= stop_px
                hit_risk = post_probs[STATE_TREND_UP] >= risk_exit_thresh and post_probs[STATE_HIGH_RISK] < 0.25
                hit_tp1 = c <= tp1_px or (c <= ema21[i] and c < entry_px * (1.0 - 2.2 * pos_fee))
                hit_tp2 = c <= tp2_px or c >= best_px * (1.0 + 0.025)

            if hit_stop or hit_risk or held >= max_hold:
                pend_action = "exit"
                pend_reason = "stop" if hit_stop else ("risk_exit" if hit_risk else "time_stop")
            elif not stage1_done and hit_tp1:
                pend_action = "partial_tp"
                pend_reason = "tp1"
            elif stage1_done and hit_tp2:
                pend_action = "exit"
                pend_reason = "tp2"
        elif i >= cooldown_until:
            p_up = post_probs[STATE_TREND_UP]
            p_risk = post_probs[STATE_HIGH_RISK]
            p_risk_nxt = next_pred[STATE_HIGH_RISK]
            ctx = context_4h[i]
            prev_c = closes[i - 1]

            # Generate candidate expert proposals (ordered by conviction).
            candidates: List[Tuple[str, int, float]] = []

            # Expert 1: hmm_rev_long (oversold pullback in non-crash regime)
            if (
                p_risk < risk_entry_cap
                and p_risk_nxt < risk_entry_cap + 0.05
                and (rsis[i] < 38.0 or c < ema21[i] - 1.25 * cur_atr)
                and (c > opens[i] or c > prev_c)
                and flows[i] > -0.15
                and c >= ema100[i] * 0.88
            ):
                candidates.append(("hmm_rev_long", 1, _clamp(0.45 + 0.55 * (1.0 - p_risk) - 0.50 * p_risk, 0.35, 1.0)))

            # Expert 2: long_pullback (trend-aligned dip buy)
            if (
                p_risk < risk_entry_cap
                and (ema20[i] > ema50[i] or p_up >= 0.45)
                and (lows[i] <= ema21[i] or rsis[i] < 48.0)
                and c > opens[i]
                and flows[i] >= -0.05
            ):
                candidates.append(("long_pullback", 1, _clamp(0.40 + 0.60 * p_up - 0.50 * p_risk, 0.35, 1.0)))

            # Expert 3: short_rebound (downtrend dead-cat-bounce short)
            if (
                allow_short
                and ema20[i] < ema50[i]
                and p_up < 0.50
                and (highs[i] >= ema21[i] or rsis[i] > 52.0)
                and c < opens[i]
                and flows[i] <= 0.05
            ):
                candidates.append(("short_rebound", -1, _clamp(0.40 + 0.55 * (1.0 - p_up), 0.35, 0.95)))

            # Filter candidates by cross-dimensional context and online self-learner.
            chosen: Tuple[str, int, float] | None = None
            best_rank = -1e9
            for exp_id, side, base_sz in candidates:
                if use_cross and not _passes_cross_filter(side, is_btc, ctx):
                    continue
                if use_learn and learner is not None:
                    if learner.is_expert_paused(exp_id):
                        if use_shadow and exp_id not in shadow_books:
                            shadow_books[exp_id] = {
                                "open": False,
                                "pend": "enter",
                                "side": side,
                                "fee": fee_long if side > 0 else fee_short,
                                "entry_px": 0.0,
                                "entry_idx": i,
                                "best_px": 0.0,
                                "rem_frac": 1.0,
                                "realized": 0.0,
                                "stage1": False,
                                "stop_px": c - stop_atr * cur_atr if side > 0 else c + stop_atr * cur_atr,
                                "tp1_px": c + tp1_atr * cur_atr if side > 0 else c - tp1_atr * cur_atr,
                                "tp2_px": c + tp2_atr * cur_atr if side > 0 else c - tp2_atr * cur_atr,
                            }
                        continue
                    w = learner.weight_for(exp_id)
                    cal = learner.calibration_scale()
                    sz = _clamp(base_sz * w * cal, 0.25, 1.0)
                    rank = w * base_sz
                else:
                    sz = base_sz
                    rank = base_sz
                if rank > best_rank:
                    best_rank = rank
                    chosen = (exp_id, side, sz)

            if chosen is not None:
                exp_id, side, sz = chosen
                pend_action = "enter"
                pend_expert = exp_id
                pend_side = side
                pend_size = sz
                if side > 0:
                    pend_stop = c - stop_atr * cur_atr
                    pend_tp1 = c + tp1_atr * cur_atr
                    pend_tp2 = c + tp2_atr * cur_atr
                else:
                    pend_stop = c + stop_atr * cur_atr
                    pend_tp1 = c - tp1_atr * cur_atr
                    pend_tp2 = c - tp2_atr * cur_atr

    if use_shadow and learner is not None and shadow_books:
        end_c = closes[eval_end - 1]
        for exp_id, sb in list(shadow_books.items()):
            if sb["open"]:
                part_pnl = sb["rem_frac"] * _leg_ret(end_c, sb["side"], sb["entry_px"], sb["fee"])
                learner.update(exp_id, sb["realized"] + part_pnl, is_shadow=True)
        shadow_books.clear()

    if in_pos:
        part_pnl = qty_total * remaining_frac * _leg_ret(closes[eval_end - 1], pos_side, entry_px, pos_fee)
        equity += trade_base_eq * part_pnl
        total_trade_ret = realized_pnl_frac + part_pnl
        trade_rets.append(total_trade_ret)
        trades_log.append({
            "entry_idx": entry_idx,
            "exit_idx": eval_end - 1,
            "side": "LONG" if pos_side > 0 else "SHORT",
            "expert": pos_expert,
            "size": round(qty_total, 3),
            "ret_pct": round(total_trade_ret * 100.0, 3),
            "stage1_hit": stage1_done,
            "reason": "segment_end",
        })
        if use_learn and learner is not None:
            learner.update(pos_expert, total_trade_ret)
        eq_curve[-1] = equity

    return {
        "equity_end": equity,
        "equity_curve": eq_curve,
        "trade_returns": trade_rets,
        "trades_log": trades_log,
        "last_post": post_probs,
        "last_next_pred": next_pred,
    }


def _side_stats(trades_log: Sequence[Dict[str, Any]], side: str) -> Dict[str, Any]:
    sub = [t["ret_pct"] for t in trades_log if t["side"] == side]
    if not sub:
        return {"trades": 0, "win_rate_pct": 0.0, "avg_ret_pct": 0.0, "sum_ret_pct": 0.0}
    wins = sum(1 for r in sub if r > 0)
    return {
        "trades": len(sub),
        "win_rate_pct": round(wins / len(sub) * 100.0, 1),
        "avg_ret_pct": round(sum(sub) / len(sub), 2),
        "sum_ret_pct": round(sum(sub), 2),
    }


def run_v4_4h_walk_forward(
    target_symbol: str,
    bars_4h: Sequence[Dict[str, Any]],
    context_4h: Sequence[Dict[str, float]],
    mode: str = "v4_twoway_cross_selflearn",
    train_bars_4h: int = 360,
    test_bars_4h: int = 180,
    fee_long_bps: float = 10.0,
    fee_short_bps: float = 12.0,
    temp: float = 2.0,
    tp1_atr: float = 1.05,
    tp2_atr: float = 2.20,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.32,
    risk_exit_thresh: float = 0.58,
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]] | None = None,
) -> Dict[str, Any]:
    features_4h = extract_asymmetric_4h_features(bars_4h)
    fold_iter = (
        list(prefit_folds)
        if prefit_folds is not None
        else fit_v2_4h_folds(bars_4h, train_bars_4h=train_bars_4h, test_bars_4h=test_bars_4h)
    )
    if mode in ("v4_long_selflearn_shadow", "v4_twoway_cross_selflearn_shadow"):
        learner: OnlineExpertLearner | None = OnlineExpertLearner(shadow_recovery=True)
    elif mode == "v4_twoway_cross_selflearn":
        learner = OnlineExpertLearner(shadow_recovery=False)
    else:
        learner = None

    eq = 1.0
    agg_curve: List[float] = [eq]
    all_trades: List[float] = []
    all_logs: List[Dict[str, Any]] = []
    fold_details: List[Dict[str, Any]] = []
    oos_start_px = None
    oos_end_px = float(bars_4h[-1]["close"])

    for idx, (fs, fe, sc, hm) in enumerate(fold_iter):
        if oos_start_px is None:
            oos_start_px = float(bars_4h[fs]["open"] or bars_4h[fs]["close"])
        oos_end_px = float(bars_4h[fe - 1]["close"])
        seg = _run_v4_4h_segment(
            target_symbol=target_symbol,
            bars_4h=bars_4h,
            features_4h=features_4h,
            context_4h=context_4h,
            hmm=hm,
            scaler=sc,
            eval_start=fs,
            eval_end=fe,
            mode=mode,
            fee_long_bps=fee_long_bps,
            fee_short_bps=fee_short_bps,
            temp=temp,
            tp1_atr=tp1_atr,
            tp2_atr=tp2_atr,
            stop_atr=stop_atr,
            risk_entry_cap=risk_entry_cap,
            risk_exit_thresh=risk_exit_thresh,
            initial_equity=eq,
            learner=learner,
        )
        fold_ret = (seg["equity_end"] / max(eq, 1e-12) - 1.0) * 100.0
        fold_bh = (
            float(bars_4h[fe - 1]["close"]) / max(float(bars_4h[fs]["open"] or bars_4h[fs]["close"]), 1e-12) - 1.0
        ) * 100.0
        eq = seg["equity_end"]
        agg_curve.extend(seg["equity_curve"][1:])
        all_trades.extend(seg["trade_returns"])
        all_logs.extend(seg["trades_log"])
        fold_details.append({
            "fold": idx + 1,
            "start_ms": int(bars_4h[fs]["open_time_ms"]),
            "end_ms": int(bars_4h[fe - 1]["close_time_ms"]),
            "return_pct": round(fold_ret, 2),
            "buy_hold_pct": round(fold_bh, 2),
            "trades": len(seg["trade_returns"]),
        })

    bh_total = ((oos_end_px / max(oos_start_px or 1.0, 1e-12)) - 1.0) * 100.0 if oos_start_px else 0.0
    m = _compute_v3_metrics(agg_curve, all_trades, len(agg_curve) - 1, bh_total, periods_per_year=6.0 * 365.0)
    m["mode"] = mode
    m["folds"] = len(fold_details)
    m["long_stats"] = _side_stats(all_logs, "LONG")
    m["short_stats"] = _side_stats(all_logs, "SHORT")
    m["fold_details"] = fold_details
    m["learner_snapshot"] = learner.snapshot() if learner is not None else None
    m["trades_log"] = all_logs
    return m


def check_v4_plateau(
    target_symbol: str,
    bars_4h: Sequence[Dict[str, Any]],
    context_4h: Sequence[Dict[str, float]],
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]],
    mode: str = "v4_twoway_cross_selflearn",
    base_tp1: float = 1.05,
    base_stop: float = 2.40,
    base_risk_cap: float = 0.32,
) -> Dict[str, Any]:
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
    for tag, tp1, st, rc in variants:
        m = run_v4_4h_walk_forward(
            target_symbol,
            bars_4h,
            context_4h,
            mode=mode,
            tp1_atr=tp1,
            stop_atr=st,
            risk_entry_cap=rc,
            prefit_folds=prefit_folds,
        )
        if m["total_return_pct"] > 0:
            pos_cnt += 1
        rows.append({
            "variant": tag,
            "tp1_atr": tp1,
            "stop_atr": st,
            "risk_entry_cap": rc,
            "win_rate_pct": m["win_rate_pct"],
            "total_return_pct": m["total_return_pct"],
            "max_drawdown_pct": m["max_drawdown_pct"],
            "profit_factor": m["profit_factor"],
            "trades": m["trades"],
        })
    return {
        "neighbors": len(rows),
        "positive_ratio": round(pos_cnt / len(rows), 3),
        "min_wr_pct": round(min(r["win_rate_pct"] for r in rows), 1),
        "max_wr_pct": round(max(r["win_rate_pct"] for r in rows), 1),
        "min_return_pct": round(min(r["total_return_pct"] for r in rows), 2),
        "max_return_pct": round(max(r["total_return_pct"] for r in rows), 2),
        "mean_return_pct": round(sum(r["total_return_pct"] for r in rows) / len(rows), 2),
        "plateau_passed": pos_cnt / len(rows) >= 0.70,
        "rows": rows,
    }
