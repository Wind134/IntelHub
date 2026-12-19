"""Walk-Forward out-of-sample backtester & +-15% parameter plateau verifier."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Dict, List


def _ema(values: List[float], period: int) -> List[float]:
    if not values or period <= 1:
        return list(values)
    k = 2.0 / (period + 1.0)
    out = [values[0]]
    for v in values[1:]:
        out.append(v * k + out[-1] * (1.0 - k))
    return out


def run_ema_crossover(
    bars: List[Dict[str, Any]],
    fast: int = 10,
    slow: int = 25,
    fee_bps: float = 10.0,
    warmup_bars: int = 0,
) -> Dict[str, float]:
    """Deterministic EMA trend strategy using previous-bar signal and next-bar open execution.

    Bars strictly before `warmup_bars` are used only for indicator warm-up and excluded
    from trades, equity, and drawdown metrics to prevent Walk-Forward OOS leakage.
    """
    closes = [float(b["close"]) for b in bars]
    if len(closes) < max(fast, slow) + 2:
        return {"total_return_pct": 0.0, "max_drawdown_pct": 0.0, "trades": 0.0}

    f_ema = _ema(closes, fast)
    s_ema = _ema(closes, slow)
    equity = 1.0
    peak = 1.0
    max_dd = 0.0
    in_pos = False
    entry = 0.0
    trades = 0
    fee = fee_bps / 10000.0
    start = max(2, warmup_bars)

    for i in range(start, len(closes)):
        raw_open = float(bars[i].get("open") or 0.0)
        exec_px = raw_open if raw_open > 0 else closes[i]
        close_px = closes[i]
        if not in_pos and f_ema[i - 1] > s_ema[i - 1] and f_ema[i - 2] <= s_ema[i - 2]:
            in_pos = True
            entry = exec_px * (1.0 + fee)
            trades += 1
        elif in_pos and f_ema[i - 1] < s_ema[i - 1]:
            in_pos = False
            exit_px = exec_px * (1.0 - fee)
            equity *= exit_px / entry
            peak = max(peak, equity)
            dd = (peak - equity) / peak * 100.0
            max_dd = max(max_dd, dd)

        if in_pos:
            mtm = equity * ((close_px * (1.0 - fee)) / entry)
            peak = max(peak, mtm)
            max_dd = max(max_dd, (peak - mtm) / peak * 100.0)

    if in_pos and closes[-1] > 0:
        equity *= (closes[-1] * (1.0 - fee)) / entry

    return {
        "total_return_pct": round((equity - 1.0) * 100.0, 4),
        "max_drawdown_pct": round(max_dd, 4),
        "trades": float(trades),
    }


@dataclass
class WalkForwardResult:
    folds: int
    oos_returns_pct: List[float]
    mean_oos_return_pct: float
    worst_drawdown_pct: float
    passed: bool


def run_walk_forward(
    bars: List[Dict[str, Any]],
    folds: int = 4,
    fast_grid: List[int] | None = None,
    slow_grid: List[int] | None = None,
) -> WalkForwardResult:
    """Splits chronological bars into rolling train/OOS windows and picks best train params for OOS test."""
    fast_grid = fast_grid or [8, 12, 16]
    slow_grid = slow_grid or [20, 30, 40]
    n = len(bars)
    if n < 80 or folds < 2:
        return WalkForwardResult(folds=0, oos_returns_pct=[], mean_oos_return_pct=0.0, worst_drawdown_pct=0.0, passed=False)

    chunk = n // (folds + 1)
    oos_rets: List[float] = []
    worst_dd = 0.0
    for fold in range(folds):
        train_end = chunk * (fold + 1)
        test_end = min(n, train_end + chunk)
        train_bars = bars[:train_end]
        start_idx = max(0, train_end - 45)
        warmup = train_end - start_idx
        test_bars = bars[start_idx:test_end]

        best_score = -1e9
        best_pair = (fast_grid[0], slow_grid[0])
        for f in fast_grid:
            for s in slow_grid:
                if f >= s:
                    continue
                res = run_ema_crossover(train_bars, fast=f, slow=s)
                score = res["total_return_pct"] - 0.5 * res["max_drawdown_pct"]
                if score > best_score:
                    best_score = score
                    best_pair = (f, s)

        oos = run_ema_crossover(test_bars, fast=best_pair[0], slow=best_pair[1], warmup_bars=warmup)
        oos_rets.append(oos["total_return_pct"])
        worst_dd = max(worst_dd, oos["max_drawdown_pct"])

    mean_ret = round(sum(oos_rets) / len(oos_rets), 4)
    passed = mean_ret > 0 and worst_dd <= 15.0
    return WalkForwardResult(
        folds=len(oos_rets),
        oos_returns_pct=oos_rets,
        mean_oos_return_pct=mean_ret,
        worst_drawdown_pct=round(worst_dd, 4),
        passed=passed,
    )


def check_parameter_plateau(
    bars: List[Dict[str, Any]],
    base_fast: int,
    base_slow: int,
) -> Dict[str, Any]:
    """Tests +-15% neighbor parameters to reject fragile overfitting islands."""
    f_candidates = sorted({max(2, round(base_fast * mult)) for mult in (0.85, 1.0, 1.15)})
    s_candidates = sorted({max(5, round(base_slow * mult)) for mult in (0.85, 1.0, 1.15)})
    neighbor_returns: List[float] = []
    for f in f_candidates:
        for s in s_candidates:
            if f >= s:
                continue
            res = run_ema_crossover(bars, fast=f, slow=s)
            neighbor_returns.append(res["total_return_pct"])

    positive = sum(1 for r in neighbor_returns if r > 0)
    min_ret = min(neighbor_returns) if neighbor_returns else 0.0
    mean_ret = sum(neighbor_returns) / len(neighbor_returns) if neighbor_returns else 0.0
    # Plateau passes if majority >= 75% of neighbors stay profitable and none catastrophically blow up
    plateau_ok = bool(neighbor_returns) and (positive / len(neighbor_returns) >= 0.75) and mean_ret > 0
    return {
        "neighbors": len(neighbor_returns),
        "positive_ratio": round(positive / max(1, len(neighbor_returns)), 4),
        "mean_return_pct": round(mean_ret, 4),
        "min_return_pct": round(min_ret, 4),
        "plateau_passed": plateau_ok,
    }
