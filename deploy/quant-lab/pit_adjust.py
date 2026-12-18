"""Strict Point-in-Time dynamic forward adjustment (no future corporate action leakage)."""

from __future__ import annotations

from typing import Any, Dict, List

from storage import CorpAction


def pit_forward_adjust(
    bars: List[Dict[str, Any]],
    corp_actions: List[CorpAction],
    as_of_ms: int,
) -> List[Dict[str, Any]]:
    """
    Computes forward-adjusted OHLCV as seen STRICTLY at `as_of_ms`.
    Corporate actions with `ex_time_ms > as_of_ms` are excluded (zero future leakage).
    """
    ordered = sorted((b for b in bars if int(b["close_time_ms"]) <= as_of_ms), key=lambda x: int(x["close_time_ms"]))
    visible_actions = sorted((a for a in corp_actions if a.ex_time_ms <= as_of_ms), key=lambda x: x.ex_time_ms)

    # Precompute reference close immediately prior to each ex_time_ms for dividend yield scaling.
    ex_prev_close: Dict[int, float] = {}
    for act in visible_actions:
        prior = 0.0
        for b in ordered:
            if int(b["close_time_ms"]) < act.ex_time_ms:
                prior = float(b["close"])
            else:
                break
        ex_prev_close[act.ex_time_ms] = prior

    out: List[Dict[str, Any]] = []
    for b in ordered:
        ts = int(b["close_time_ms"])
        price_factor = 1.0
        vol_factor = 1.0
        for act in visible_actions:
            if ts < act.ex_time_ms:
                ratio = act.split_ratio if act.split_ratio > 0 else 1.0
                div_factor = 1.0
                prior_c = ex_prev_close.get(act.ex_time_ms, 0.0)
                if act.cash_div > 0 and prior_c > act.cash_div:
                    div_factor = (prior_c - act.cash_div) / prior_c
                price_factor *= (1.0 / ratio) * div_factor
                vol_factor *= ratio

        adj = dict(b)
        adj["open"] = round(float(b["open"]) * price_factor, 6)
        adj["high"] = round(float(b["high"]) * price_factor, 6)
        adj["low"] = round(float(b["low"]) * price_factor, 6)
        adj["close"] = round(float(b["close"]) * price_factor, 6)
        adj["volume"] = round(float(b["volume"]) * vol_factor, 4)
        adj["adjusted"] = True
        adj["as_of_ms"] = as_of_ms
        out.append(adj)
    return out
