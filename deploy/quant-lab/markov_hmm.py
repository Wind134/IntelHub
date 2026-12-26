"""Pure-stdlib 3-state diagonal Gaussian HMM for 30m crypto regime recognition & backtesting."""

from __future__ import annotations

import math
from dataclasses import dataclass
from typing import Any, Dict, List, Sequence, Tuple

STATE_TREND_UP = 0
STATE_CHOP_RANGE = 1
STATE_HIGH_RISK = 2

STATE_CODES = ("TREND_UP", "CHOP_RANGE", "HIGH_RISK")
STATE_LABELS_ZH = ("平稳上涨期", "横盘震荡期", "高波动风险期")

_LOG_2PI = math.log(2.0 * math.pi)
_NEG_INF = -1e300
_PARKINSON_DENOM = math.sqrt(4.0 * math.log(2.0))


def _logsumexp(vals: Sequence[float]) -> float:
    m = max(vals)
    if m <= _NEG_INF * 0.5:
        return _NEG_INF
    s = 0.0
    for v in vals:
        s += math.exp(v - m)
    return m + math.log(max(s, 1e-300))


def _ema(values: Sequence[float], period: int) -> List[float]:
    if not values:
        return []
    if period <= 1:
        return list(values)
    k = 2.0 / (period + 1.0)
    out = [float(values[0])]
    for v in values[1:]:
        out.append(float(v) * k + out[-1] * (1.0 - k))
    return out


def _atr(bars: Sequence[Dict[str, Any]], period: int = 14) -> List[float]:
    n = len(bars)
    if n == 0:
        return []
    trs: List[float] = []
    for i, b in enumerate(bars):
        h = float(b["high"])
        l = float(b["low"])
        if i == 0:
            tr = max(h - l, 1e-12)
        else:
            pc = float(bars[i - 1]["close"])
            tr = max(h - l, abs(h - pc), abs(l - pc), 1e-12)
        trs.append(tr)
    return _ema(trs, period)


def _vol_avg(bars: Sequence[Dict[str, Any]], period: int = 10) -> List[float]:
    out: List[float] = []
    running = 0.0
    for i, b in enumerate(bars):
        v = float(b.get("volume") or 0.0)
        running += v
        if i >= period:
            running -= float(bars[i - period].get("volume") or 0.0)
            out.append(running / period)
        else:
            out.append(running / (i + 1))
    return out


def _clamp(val: float, lo: float, hi: float) -> float:
    return lo if val < lo else (hi if val > hi else val)


def extract_crypto_30m_features(
    bars: Sequence[Dict[str, Any]],
    use_funding: bool = False,
) -> List[List[float] | None]:
    """Compute strictly causal per-bar observation vectors aligned to `bars`.

    Index < 12 returns None (insufficient warm-up history).
    Dimensions: [ret_30m, vol_6h, flow_2h, (optional) funding_bps].
    """
    n = len(bars)
    rets: List[float] = [0.0] * n
    parks: List[float] = [0.0] * n
    flows: List[float] = [0.0] * n

    for i, b in enumerate(bars):
        c = max(float(b["close"]), 1e-12)
        h = max(float(b["high"]), 1e-12)
        l = max(float(b["low"]), 1e-12)
        if i > 0:
            pc = max(float(bars[i - 1]["close"]), 1e-12)
            rets[i] = math.log(c / pc)
        parks[i] = max(0.0, math.log(max(h, l) / min(h, l))) / _PARKINSON_DENOM
        vol = float(b.get("volume") or 0.0)
        taker = float(b.get("taker_buy_base_vol") if b.get("taker_buy_base_vol") is not None else 0.5 * vol)
        if vol > 1e-12:
            flows[i] = _clamp((2.0 * taker - vol) / vol, -1.0, 1.0)
        else:
            flows[i] = 0.0

    out: List[List[float] | None] = [None] * n
    for i in range(12, n):
        # 12-bar rolling std of 30m log returns
        win_r = rets[i - 11 : i + 1]
        mean_r = sum(win_r) / 12.0
        var_r = sum((x - mean_r) ** 2 for x in win_r) / 12.0
        std_12 = math.sqrt(max(var_r, 0.0))
        # 6-bar mean Parkinson range
        park_6 = sum(parks[i - 5 : i + 1]) / 6.0
        vol_6h = 0.5 * std_12 + 0.5 * park_6
        # 4-bar mean active buy/sell imbalance (2 hours)
        flow_2h = sum(flows[i - 3 : i + 1]) / 4.0

        vec = [rets[i], vol_6h, flow_2h]
        if use_funding:
            fr = float(bars[i].get("funding_rate") or 0.0)
            vec.append(fr * 10000.0)
        out[i] = vec
    return out


class StandardScaler:
    """Training-only z-score scaler with outlier clipping."""

    def __init__(self, means: Sequence[float], stds: Sequence[float], clip: float = 5.0) -> None:
        self.means = list(means)
        self.stds = [max(float(s), 1e-9) for s in stds]
        self.clip = clip

    @classmethod
    def fit(cls, rows: Sequence[Sequence[float]], clip: float = 5.0) -> "StandardScaler":
        if not rows:
            raise ValueError("cannot fit StandardScaler on empty rows")
        dims = len(rows[0])
        n = float(len(rows))
        means = [sum(r[d] for r in rows) / n for d in range(dims)]
        stds = [
            math.sqrt(max(sum((r[d] - means[d]) ** 2 for r in rows) / n, 1e-12))
            for d in range(dims)
        ]
        return cls(means, stds, clip=clip)

    def transform_one(self, row: Sequence[float]) -> List[float]:
        return [
            _clamp((float(row[d]) - self.means[d]) / self.stds[d], -self.clip, self.clip)
            for d in range(len(self.means))
        ]

    def transform(self, rows: Sequence[Sequence[float]]) -> List[List[float]]:
        return [self.transform_one(r) for r in rows]


class GaussianHMM3:
    """Deterministic 3-state diagonal Gaussian HMM trained via log-space Baum-Welch EM."""

    K = 3

    def __init__(
        self,
        pi: Sequence[float],
        trans: Sequence[Sequence[float]],
        means: Sequence[Sequence[float]],
        variances: Sequence[Sequence[float]],
        var_floor: float = 0.05,
    ) -> None:
        self.pi = list(pi)
        self.trans = [list(row) for row in trans]
        self.means = [list(row) for row in means]
        self.variances = [[max(float(v), var_floor) for v in row] for row in variances]
        self.var_floor = var_floor
        self.dims = len(means[0])
        self._refresh_log_params()

    def _refresh_log_params(self) -> None:
        self._log_pi = [math.log(max(p, 1e-12)) for p in self.pi]
        self._log_trans = [[math.log(max(p, 1e-12)) for p in row] for row in self.trans]
        self._const = [
            -0.5 * sum(_LOG_2PI + math.log(v) for v in self.variances[k])
            for k in range(self.K)
        ]
        self._inv_var = [[1.0 / v for v in self.variances[k]] for k in range(self.K)]

    def _log_emit(self, obs: Sequence[float], k: int) -> float:
        mk = self.means[k]
        ivk = self._inv_var[k]
        quad = 0.0
        for d in range(self.dims):
            diff = obs[d] - mk[d]
            quad += diff * diff * ivk[d]
        return self._const[k] - 0.5 * quad

    def _deterministic_init_params(
        rows: Sequence[Sequence[float]],
        var_floor: float,
    ) -> Tuple[List[float], List[List[float]], List[List[float]], List[List[float]]]:
        dims = len(rows[0])
        # Sort by volatility feature (dim 1) to isolate high-volatility tail.
        by_vol = sorted(rows, key=lambda r: r[1])
        cut_high = max(1, int(len(by_vol) * 0.80))
        high_bucket = by_vol[cut_high:]
        calm_bucket = by_vol[:cut_high]
        # Split calm observations by return + 0.5 * flow into trend-up vs chop/weak.
        calm_sorted = sorted(calm_bucket, key=lambda r: r[0] + 0.5 * (r[2] if dims > 2 else 0.0))
        mid = max(1, len(calm_sorted) // 2)
        chop_bucket = calm_sorted[:mid]
        up_bucket = calm_sorted[mid:] or calm_sorted[-1:]

        buckets = (up_bucket, chop_bucket, high_bucket)
        means: List[List[float]] = []
        variances: List[List[float]] = []
        for bucket in buckets:
            bn = float(len(bucket))
            m = [sum(r[d] for r in bucket) / bn for d in range(dims)]
            v = [
                max(var_floor, sum((r[d] - m[d]) ** 2 for r in bucket) / bn)
                for d in range(dims)
            ]
            means.append(m)
            variances.append(v)

        pi = [0.35, 0.45, 0.20]
        trans = [
            [0.86, 0.10, 0.04],
            [0.10, 0.84, 0.06],
            [0.05, 0.11, 0.84],
        ]
        return pi, trans, means, variances

    @classmethod
    def fit(
        cls,
        rows: Sequence[Sequence[float]],
        max_iter: int = 35,
        tol: float = 1e-4,
        var_floor: float = 0.05,
        dirichlet_alpha: float = 1e-3,
    ) -> "GaussianHMM3":
        if len(rows) < 30:
            raise ValueError("need at least 30 observations to fit GaussianHMM3")
        k_cnt = cls.K
        dims = len(rows[0])
        pi, trans, means, variances = cls._deterministic_init_params(rows, var_floor)
        hmm = cls(pi, trans, means, variances, var_floor=var_floor)
        t_len = len(rows)
        prev_ll = _NEG_INF

        for _ in range(max_iter):
            log_emit = [[hmm._log_emit(rows[t], k) for k in range(k_cnt)] for t in range(t_len)]

            # Forward recursion (log space)
            alpha = [[0.0] * k_cnt for _ in range(t_len)]
            for k in range(k_cnt):
                alpha[0][k] = hmm._log_pi[k] + log_emit[0][k]
            for t in range(1, t_len):
                prev_a = alpha[t - 1]
                cur_a = alpha[t]
                le = log_emit[t]
                for j in range(k_cnt):
                    vals = [prev_a[i] + hmm._log_trans[i][j] for i in range(k_cnt)]
                    cur_a[j] = _logsumexp(vals) + le[j]

            ll = _logsumexp(alpha[t_len - 1])

            # Backward recursion (log space)
            beta = [[0.0] * k_cnt for _ in range(t_len)]
            for t in range(t_len - 2, -1, -1):
                nxt_b = beta[t + 1]
                nxt_e = log_emit[t + 1]
                cur_b = beta[t]
                for i in range(k_cnt):
                    lt_i = hmm._log_trans[i]
                    vals = [lt_i[j] + nxt_e[j] + nxt_b[j] for j in range(k_cnt)]
                    cur_b[i] = _logsumexp(vals)

            # Accumulate expected counts directly without keeping full xi[T][K][K]
            gamma_sum = [0.0] * k_cnt
            pi_new = [0.0] * k_cnt
            xi_sum = [[dirichlet_alpha] * k_cnt for _ in range(k_cnt)]
            mean_acc = [[0.0] * dims for _ in range(k_cnt)]
            sq_acc = [[0.0] * dims for _ in range(k_cnt)]

            for t in range(t_len):
                at = alpha[t]
                bt = beta[t]
                obs = rows[t]
                for k in range(k_cnt):
                    g = math.exp(max(at[k] + bt[k] - ll, -700.0))
                    gamma_sum[k] += g
                    if t == 0:
                        pi_new[k] += g
                    mk = mean_acc[k]
                    sk = sq_acc[k]
                    for d in range(dims):
                        x = obs[d]
                        mk[d] += g * x
                        sk[d] += g * x * x
                if t < t_len - 1:
                    nxt_e = log_emit[t + 1]
                    nxt_b = beta[t + 1]
                    for i in range(k_cnt):
                        ai = at[i] - ll
                        lt_i = hmm._log_trans[i]
                        xi_i = xi_sum[i]
                        for j in range(k_cnt):
                            xi_i[j] += math.exp(max(ai + lt_i[j] + nxt_e[j] + nxt_b[j], -700.0))

            # M-step
            pi_tot = sum(pi_new) + 3.0 * dirichlet_alpha
            hmm.pi = [(p + dirichlet_alpha) / pi_tot for p in pi_new]
            for i in range(k_cnt):
                row_tot = sum(xi_sum[i])
                hmm.trans[i] = [v / row_tot for v in xi_sum[i]]
            for k in range(k_cnt):
                denom = max(gamma_sum[k], 1e-9)
                mk = [mean_acc[k][d] / denom for d in range(dims)]
                vk = [max(var_floor, sq_acc[k][d] / denom - mk[d] * mk[d]) for d in range(dims)]
                hmm.means[k] = mk
                hmm.variances[k] = vk
            hmm._refresh_log_params()

            if abs(ll - prev_ll) < tol * max(1.0, abs(prev_ll)):
                break
            prev_ll = ll

        hmm.canonicalize_states()
        return hmm

    def canonicalize_states(self) -> None:
        """Permute states to canonical order: 0=TREND_UP, 1=CHOP_RANGE, 2=HIGH_RISK."""
        high_idx = max(range(self.K), key=lambda k: self.means[k][1])
        rem = [k for k in range(self.K) if k != high_idx]
        up_idx = max(
            rem,
            key=lambda k: self.means[k][0] + 0.5 * (self.means[k][2] if self.dims > 2 else 0.0),
        )
        chop_idx = [k for k in rem if k != up_idx][0]
        order = [up_idx, chop_idx, high_idx]

        self.pi = [self.pi[i] for i in order]
        self.trans = [[self.trans[i][j] for j in order] for i in order]
        self.means = [self.means[i] for i in order]
        self.variances = [self.variances[i] for i in order]
        self._refresh_log_params()

    def filter_step(
        self,
        prev_post: Sequence[float] | None,
        obs_std: Sequence[float],
        temp: float = 1.0,
    ) -> Tuple[List[float], List[float]]:
        """One causal forward-filter update with optional emission temperature softening.

        Returns (posterior_probs_at_t, predicted_probs_at_t_plus_1).
        """
        if prev_post is None:
            prior = list(self.pi)
        else:
            prior = [
                sum(prev_post[i] * self.trans[i][j] for i in range(self.K))
                for j in range(self.K)
            ]
        inv_t = 1.0 / max(float(temp), 1e-6)
        log_unnorm = [
            math.log(max(prior[k], 1e-12)) + self._log_emit(obs_std, k) * inv_t
            for k in range(self.K)
        ]
        log_norm = _logsumexp(log_unnorm)
        post = [math.exp(max(v - log_norm, -700.0)) for v in log_unnorm]
        s = sum(post)
        if s > 0:
            post = [p / s for p in post]
        next_pred = [
            sum(post[i] * self.trans[i][j] for i in range(self.K))
            for j in range(self.K)
        ]
        return post, next_pred

    def filter_sequence(
        self,
        obs_list: Sequence[Sequence[float]],
        init_post: Sequence[float] | None = None,
        temp: float = 1.0,
    ) -> Tuple[List[List[float]], List[List[float]]]:
        posts: List[List[float]] = []
        preds: List[List[float]] = []
        cur = list(init_post) if init_post is not None else None
        for obs in obs_list:
            cur, nxt = self.filter_step(cur, obs, temp=temp)
            posts.append(cur)
            preds.append(nxt)
        return posts, preds


def format_plain_status(post_probs: Sequence[float], next_pred_probs: Sequence[float]) -> str:
    """Format state probabilities into plain Chinese with zero engineering jargon."""
    top_idx = max(range(len(STATE_LABELS_ZH)), key=lambda i: post_probs[i])
    top_label = STATE_LABELS_ZH[top_idx]
    top_pct = round(post_probs[top_idx] * 100)
    risk_next_pct = round(next_pred_probs[STATE_HIGH_RISK] * 100)
    if top_idx == STATE_HIGH_RISK:
        return f"当前大概率处于「{top_label}」（{top_pct}%）· 建议控制仓位、等待波动回落（下一周期高风险概率 {risk_next_pct}%）"
    return f"当前大概率处于「{top_label}」（{top_pct}%）· 下一周期转入高波动风险概率 {risk_next_pct}%"


def _compute_metrics(
    equity_curve: Sequence[float],
    trade_returns: Sequence[float],
    bars_count: int,
    buy_hold_pct: float,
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
            sharpe = (mean_sr / std_sr) * math.sqrt(48.0 * 365.0)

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


def _run_strategy_segment(
    bars: Sequence[Dict[str, Any]],
    features: Sequence[List[float] | None],
    hmm: GaussianHMM3 | None,
    scaler: StandardScaler | None,
    eval_start: int,
    eval_end: int,
    mode: str,
    fee_bps: float = 10.0,
    up_thresh: float = 0.50,
    risk_entry_cap: float = 0.25,
    risk_exit_thresh: float = 0.50,
    atr_stop_mult: float = 2.0,
    vol_mult: float = 1.15,
    trail_arm_pct: float = 0.015,
    trail_drop_pct: float = 0.030,
    filter_warmup_bars: int = 48,
    initial_equity: float = 1.0,
) -> Dict[str, Any]:
    """Execute one causal backtest segment [eval_start, eval_end) with next-bar-open fills."""
    closes = [float(b["close"]) for b in bars[:eval_end]]
    opens = [float(b["open"]) for b in bars[:eval_end]]
    ema9 = _ema(closes, 9)
    ema21 = _ema(closes, 21)
    atrs = _atr(bars[:eval_end], 14)
    vol_avgs = _vol_avg(bars[:eval_end], 10)
    fee = fee_bps / 10000.0

    # Causal warm-start of HMM forward filter using strictly past bars before eval_start.
    post_probs: List[float] | None = None
    next_pred: List[float] = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]
    if hmm is not None and scaler is not None:
        w_start = max(12, eval_start - filter_warmup_bars)
        for j in range(w_start, eval_start):
            fv = features[j]
            if fv is not None:
                post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(fv))

    equity = initial_equity
    eq_curve: List[float] = [equity]
    trade_rets: List[float] = []
    trades_log: List[Dict[str, Any]] = []

    in_pos = False
    pos_kind = ""  # "trend" | "chop"
    pos_size = 0.0
    entry_px = 0.0
    entry_idx = -1
    stop_px = 0.0
    peak_px = 0.0

    pending_action: str | None = None  # "enter_trend" | "enter_chop" | "exit"
    pending_size = 0.0
    pending_stop = 0.0
    pending_reason = ""

    for i in range(eval_start, eval_end):
        # 1. Execute signal decided at previous bar close using current bar open.
        fill_px = opens[i] if opens[i] > 0 else closes[i]
        if pending_action == "exit" and in_pos:
            eff_exit = fill_px * (1.0 - fee)
            leg_ret = (eff_exit / entry_px) - 1.0
            equity *= 1.0 + pos_size * leg_ret
            trade_rets.append(pos_size * leg_ret)
            trades_log.append({
                "entry_idx": entry_idx,
                "exit_idx": i,
                "kind": pos_kind,
                "size": round(pos_size, 3),
                "ret_pct": round(pos_size * leg_ret * 100.0, 3),
                "reason": pending_reason,
            })
            in_pos = False
            pos_kind = ""
            pos_size = 0.0
            pending_action = None
        elif pending_action in ("enter_trend", "enter_chop") and not in_pos:
            in_pos = True
            pos_kind = "trend" if pending_action == "enter_trend" else "chop"
            pos_size = pending_size
            entry_px = fill_px * (1.0 + fee)
            entry_idx = i
            peak_px = fill_px
            stop_px = pending_stop
            pending_action = None

        # 2. Update causal HMM belief with bar i close observation.
        if hmm is not None and scaler is not None and features[i] is not None:
            post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(features[i]))

        # 3. Mark-to-market equity at bar i close.
        c = closes[i]
        if in_pos:
            if c > peak_px:
                peak_px = c
            mtm_ret = ((c * (1.0 - fee)) / entry_px) - 1.0
            eq_curve.append(equity * (1.0 + pos_size * mtm_ret))
        else:
            eq_curve.append(equity)

        # No point queuing orders on the final bar of the window.
        if i >= eval_end - 1 or i < 2:
            continue

        cur_atr = max(atrs[i], c * 0.002)
        cur_vol = float(bars[i].get("volume") or 0.0)
        flow_2h = features[i][2] if features[i] is not None else 0.0

        # 4. Queue decision for bar i+1 open (strictly using info <= i).
        if in_pos:
            hit_stop = c <= stop_px
            if pos_kind == "trend":
                hit_trail = peak_px >= entry_px * (1.0 + trail_arm_pct) and c <= peak_px * (1.0 - trail_drop_pct)
                hit_ema = ema9[i] < ema21[i]
                hit_hmm_risk = (
                    mode != "baseline"
                    and post_probs is not None
                    and (post_probs[STATE_HIGH_RISK] >= risk_exit_thresh or next_pred[STATE_HIGH_RISK] >= risk_exit_thresh)
                )
                if hit_stop or hit_trail or hit_ema or hit_hmm_risk:
                    pending_action = "exit"
                    pending_reason = (
                        "risk_exit" if hit_hmm_risk
                        else ("stop" if hit_stop else ("trail" if hit_trail else "ema_cross"))
                    )
            else:
                # Chop mean-reversion sleeve
                hit_target = c >= ema21[i]
                hit_hmm_risk = (
                    post_probs is not None and post_probs[STATE_HIGH_RISK] >= 0.38
                )
                if hit_stop or hit_target or hit_hmm_risk:
                    pending_action = "exit"
                    pending_reason = "chop_risk" if hit_hmm_risk else ("chop_stop" if hit_stop else "chop_tp")
        else:
            mom_trigger = ema9[i] > ema21[i] and cur_vol >= vol_mult * max(vol_avgs[i], 1e-12) and c > opens[i]
            if mode == "baseline":
                if mom_trigger:
                    pending_action = "enter_trend"
                    pending_size = 1.0
                    pending_stop = c - atr_stop_mult * cur_atr
            elif post_probs is not None:
                p_up = post_probs[STATE_TREND_UP]
                p_chop = post_probs[STATE_CHOP_RANGE]
                p_risk = post_probs[STATE_HIGH_RISK]
                p_risk_nxt = next_pred[STATE_HIGH_RISK]

                if (
                    mom_trigger
                    and p_up >= up_thresh
                    and p_risk < risk_entry_cap
                    and p_risk_nxt < risk_entry_cap + 0.05
                    and flow_2h >= -0.02
                ):
                    pending_action = "enter_trend"
                    pending_size = _clamp((p_up - p_risk) / 0.75, 0.30, 1.0)
                    pending_stop = c - atr_stop_mult * cur_atr
                elif (
                    mode == "hmm_switch"
                    and p_chop >= 0.55
                    and p_risk < 0.20
                    and c < ema21[i] - 1.6 * cur_atr
                    and c > opens[i]
                    and flow_2h >= -0.05
                ):
                    pending_action = "enter_chop"
                    pending_size = 0.40
                    pending_stop = c - 1.5 * cur_atr

    # Settle open position at segment end close for clean fold equity accounting.
    if in_pos:
        eff_exit = closes[eval_end - 1] * (1.0 - fee)
        leg_ret = (eff_exit / entry_px) - 1.0
        equity *= 1.0 + pos_size * leg_ret
        trade_rets.append(pos_size * leg_ret)
        trades_log.append({
            "entry_idx": entry_idx,
            "exit_idx": eval_end - 1,
            "kind": pos_kind,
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


def run_baseline_30m(
    bars: Sequence[Dict[str, Any]],
    warmup_bars: int = 48,
    fee_bps: float = 10.0,
    atr_stop_mult: float = 2.0,
    vol_mult: float = 1.15,
) -> Dict[str, Any]:
    features = extract_crypto_30m_features(bars, use_funding=False)
    seg = _run_strategy_segment(
        bars=bars,
        features=features,
        hmm=None,
        scaler=None,
        eval_start=max(12, warmup_bars),
        eval_end=len(bars),
        mode="baseline",
        fee_bps=fee_bps,
        atr_stop_mult=atr_stop_mult,
        vol_mult=vol_mult,
    )
    bh_pct = (float(bars[-1]["close"]) / max(float(bars[max(12, warmup_bars)]["close"]), 1e-12) - 1.0) * 100.0
    res = _compute_metrics(seg["equity_curve"], seg["trade_returns"], len(bars) - max(12, warmup_bars), bh_pct)
    res["trades_log"] = seg["trades_log"]
    return res


def run_hmm_regime_momentum(
    bars: Sequence[Dict[str, Any]],
    hmm: GaussianHMM3,
    scaler: StandardScaler,
    warmup_bars: int = 48,
    use_funding: bool = False,
    fee_bps: float = 10.0,
    up_thresh: float = 0.50,
    risk_entry_cap: float = 0.25,
    risk_exit_thresh: float = 0.50,
    atr_stop_mult: float = 2.0,
    vol_mult: float = 1.15,
) -> Dict[str, Any]:
    features = extract_crypto_30m_features(bars, use_funding=use_funding)
    seg = _run_strategy_segment(
        bars=bars,
        features=features,
        hmm=hmm,
        scaler=scaler,
        eval_start=max(12, warmup_bars),
        eval_end=len(bars),
        mode="hmm_mom",
        fee_bps=fee_bps,
        up_thresh=up_thresh,
        risk_entry_cap=risk_entry_cap,
        risk_exit_thresh=risk_exit_thresh,
        atr_stop_mult=atr_stop_mult,
        vol_mult=vol_mult,
    )
    bh_pct = (float(bars[-1]["close"]) / max(float(bars[max(12, warmup_bars)]["close"]), 1e-12) - 1.0) * 100.0
    res = _compute_metrics(seg["equity_curve"], seg["trade_returns"], len(bars) - max(12, warmup_bars), bh_pct)
    res["trades_log"] = seg["trades_log"]
    return res


def run_hmm_regime_switching(
    bars: Sequence[Dict[str, Any]],
    hmm: GaussianHMM3,
    scaler: StandardScaler,
    warmup_bars: int = 48,
    use_funding: bool = False,
    fee_bps: float = 10.0,
    up_thresh: float = 0.50,
    risk_entry_cap: float = 0.25,
    risk_exit_thresh: float = 0.50,
    atr_stop_mult: float = 2.0,
    vol_mult: float = 1.15,
) -> Dict[str, Any]:
    features = extract_crypto_30m_features(bars, use_funding=use_funding)
    seg = _run_strategy_segment(
        bars=bars,
        features=features,
        hmm=hmm,
        scaler=scaler,
        eval_start=max(12, warmup_bars),
        eval_end=len(bars),
        mode="hmm_switch",
        fee_bps=fee_bps,
        up_thresh=up_thresh,
        risk_entry_cap=risk_entry_cap,
        risk_exit_thresh=risk_exit_thresh,
        atr_stop_mult=atr_stop_mult,
        vol_mult=vol_mult,
    )
    bh_pct = (float(bars[-1]["close"]) / max(float(bars[max(12, warmup_bars)]["close"]), 1e-12) - 1.0) * 100.0
    res = _compute_metrics(seg["equity_curve"], seg["trade_returns"], len(bars) - max(12, warmup_bars), bh_pct)
    res["trades_log"] = seg["trades_log"]
    return res


@dataclass
class WalkForwardHMMResult:
    mode: str
    use_funding: bool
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


def fit_walk_forward_models(
    bars: Sequence[Dict[str, Any]],
    use_funding: bool = False,
    train_bars: int = 960,
    test_bars: int = 480,
    em_max_iter: int = 35,
) -> List[Tuple[int, int, StandardScaler, GaussianHMM3]]:
    """Pre-fit strictly causal rolling HMM models for each non-overlapping OOS fold."""
    n = len(bars)
    features = extract_crypto_30m_features(bars, use_funding=use_funding)
    fitted: List[Tuple[int, int, StandardScaler, GaussianHMM3]] = []
    fold_start = max(train_bars, 48)
    while fold_start + 48 <= n:
        fold_end = min(n, fold_start + test_bars)
        tr_start = max(12, fold_start - train_bars)
        train_rows = [features[j] for j in range(tr_start, fold_start) if features[j] is not None]
        scaler = StandardScaler.fit(train_rows)
        hmm = GaussianHMM3.fit(scaler.transform(train_rows), max_iter=em_max_iter)
        fitted.append((fold_start, fold_end, scaler, hmm))
        fold_start = fold_end
    return fitted


def run_walk_forward_hmm(
    bars: Sequence[Dict[str, Any]],
    mode: str = "hmm_mom",
    use_funding: bool = False,
    train_bars: int = 960,
    test_bars: int = 480,
    fee_bps: float = 10.0,
    up_thresh: float = 0.50,
    risk_entry_cap: float = 0.25,
    risk_exit_thresh: float = 0.50,
    atr_stop_mult: float = 2.0,
    vol_mult: float = 1.15,
    em_max_iter: int = 35,
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]] | None = None,
) -> WalkForwardHMMResult:
    """Strictly causal rolling Walk-Forward evaluation across non-overlapping OOS windows."""
    n = len(bars)
    features = extract_crypto_30m_features(bars, use_funding=use_funding)

    eq = 1.0
    agg_curve: List[float] = [eq]
    all_trades: List[float] = []
    fold_rets: List[float] = []
    fold_details: List[Dict[str, Any]] = []
    oos_start_px = None
    oos_end_px = float(bars[-1]["close"]) if bars else 1.0
    last_post: List[float] | None = None
    last_pred: List[float] | None = None

    if prefit_folds is not None and mode != "baseline":
        fold_iter = [(fs, fe, sc, hm) for (fs, fe, sc, hm) in prefit_folds]
    else:
        fold_iter = []
        fold_start = max(train_bars, 48)
        while fold_start + 48 <= n:
            fold_end = min(n, fold_start + test_bars)
            hmm: GaussianHMM3 | None = None
            scaler: StandardScaler | None = None
            if mode != "baseline":
                tr_start = max(12, fold_start - train_bars)
                train_rows = [features[j] for j in range(tr_start, fold_start) if features[j] is not None]
                scaler = StandardScaler.fit(train_rows)
                hmm = GaussianHMM3.fit(scaler.transform(train_rows), max_iter=em_max_iter)
            fold_iter.append((fold_start, fold_end, scaler, hmm))
            fold_start = fold_end

    for fold_idx, (fold_start, fold_end, scaler, hmm) in enumerate(fold_iter):
        if oos_start_px is None:
            oos_start_px = float(bars[fold_start]["open"] or bars[fold_start]["close"])
        oos_end_px = float(bars[fold_end - 1]["close"])

        seg = _run_strategy_segment(
            bars=bars,
            features=features,
            hmm=hmm,
            scaler=scaler,
            eval_start=fold_start,
            eval_end=fold_end,
            mode=mode,
            fee_bps=fee_bps,
            up_thresh=up_thresh,
            risk_entry_cap=risk_entry_cap,
            risk_exit_thresh=risk_exit_thresh,
            atr_stop_mult=atr_stop_mult,
            vol_mult=vol_mult,
            initial_equity=eq,
        )
        fold_ret = (seg["equity_end"] / max(eq, 1e-12) - 1.0) * 100.0
        fold_bh = (
            float(bars[fold_end - 1]["close"])
            / max(float(bars[fold_start]["open"] or bars[fold_start]["close"]), 1e-12)
            - 1.0
        ) * 100.0
        eq = seg["equity_end"]
        agg_curve.extend(seg["equity_curve"][1:])
        all_trades.extend(seg["trade_returns"])
        fold_rets.append(round(fold_ret, 2))
        fold_details.append({
            "fold": fold_idx + 1,
            "start_ms": int(bars[fold_start]["open_time_ms"]),
            "end_ms": int(bars[fold_end - 1]["close_time_ms"]),
            "return_pct": round(fold_ret, 2),
            "buy_hold_pct": round(fold_bh, 2),
            "trades": len(seg["trade_returns"]),
        })
        last_post = seg["last_post"]
        last_pred = seg["last_next_pred"]

    bh_total = ((oos_end_px / max(oos_start_px or 1.0, 1e-12)) - 1.0) * 100.0 if oos_start_px else 0.0
    m = _compute_metrics(agg_curve, all_trades, len(agg_curve) - 1, bh_total)
    pos_ratio = (sum(1 for r in fold_rets if r > 0) / len(fold_rets)) if fold_rets else 0.0

    return WalkForwardHMMResult(
        mode=mode,
        use_funding=use_funding,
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


def check_hmm_plateau(
    bars: Sequence[Dict[str, Any]],
    mode: str = "hmm_mom",
    use_funding: bool = False,
    base_up: float = 0.50,
    base_risk_exit: float = 0.50,
    base_atr_stop: float = 2.0,
    train_bars: int = 960,
    test_bars: int = 480,
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]] | None = None,
) -> Dict[str, Any]:
    """Perturb key thresholds by +-15% to verify parameter robustness."""
    variants = [
        ("base", base_up, base_risk_exit, base_atr_stop),
        ("up_low", round(base_up * 0.85, 3), base_risk_exit, base_atr_stop),
        ("up_high", round(base_up * 1.15, 3), base_risk_exit, base_atr_stop),
        ("risk_low", base_up, round(base_risk_exit * 0.85, 3), base_atr_stop),
        ("risk_high", base_up, round(base_risk_exit * 1.15, 3), base_atr_stop),
        ("stop_tight", base_up, base_risk_exit, round(base_atr_stop * 0.85, 3)),
        ("stop_wide", base_up, base_risk_exit, round(base_atr_stop * 1.15, 3)),
    ]
    if prefit_folds is None and mode != "baseline":
        prefit_folds = fit_walk_forward_models(
            bars, use_funding=use_funding, train_bars=train_bars, test_bars=test_bars, em_max_iter=25
        )
    base_wf = run_walk_forward_hmm(
        bars, mode=mode, use_funding=use_funding, train_bars=train_bars, test_bars=test_bars,
        up_thresh=base_up, risk_exit_thresh=base_risk_exit, atr_stop_mult=base_atr_stop,
        em_max_iter=25, prefit_folds=prefit_folds,
    )
    rows: List[Dict[str, Any]] = []
    pos_cnt = 0
    for tag, ut, re, ast in variants:
        wf = base_wf if tag == "base" else run_walk_forward_hmm(
            bars, mode=mode, use_funding=use_funding, train_bars=train_bars, test_bars=test_bars,
            up_thresh=ut, risk_exit_thresh=re, atr_stop_mult=ast, em_max_iter=25,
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
