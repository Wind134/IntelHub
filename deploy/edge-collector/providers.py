"""Multi-source A-share data providers (AKShare primary + BaoStock fallback) with exponential backoff."""

from __future__ import annotations

import time
from typing import Any, Callable, Dict, List, Optional


class RateLimitError(RuntimeError):
    """Signals upstream throttle/rate-limit to trigger exponential backoff & failover."""


def run_with_backoff(
    fn: Callable[[], List[Dict[str, Any]]],
    max_attempts: int = 3,
    base_delay_sec: float = 1.0,
    sleep_fn: Optional[Callable[[float], None]] = None,
) -> List[Dict[str, Any]]:
    slp = sleep_fn or time.sleep
    last_exc: Optional[Exception] = None
    for attempt in range(max_attempts):
        try:
            return fn()
        except RateLimitError as exc:
            last_exc = exc
            if attempt + 1 < max_attempts:
                slp(base_delay_sec * (2 ** attempt))
        except Exception as exc:
            last_exc = exc
            if attempt + 1 < max_attempts:
                slp(base_delay_sec * (2 ** attempt))
    assert last_exc is not None
    raise last_exc


class CNDataRouter:
    """Fetches raw unadjusted CN 1m bars from primary (AKShare) with automatic BaoStock fallback."""

    def __init__(
        self,
        primary_fn: Callable[[List[str]], List[Dict[str, Any]]],
        fallback_fn: Optional[Callable[[List[str]], List[Dict[str, Any]]]] = None,
        sleep_fn: Optional[Callable[[float], None]] = None,
    ) -> None:
        self.primary_fn = primary_fn
        self.fallback_fn = fallback_fn
        self.sleep_fn = sleep_fn or time.sleep

    def fetch_bars(self, symbols: List[str]) -> List[Dict[str, Any]]:
        try:
            bars = run_with_backoff(
                lambda: self.primary_fn(symbols),
                max_attempts=3,
                base_delay_sec=1.0,
                sleep_fn=self.sleep_fn,
            )
            if bars:
                return _ensure_unadjusted(bars, source="akshare")
        except Exception:
            if self.fallback_fn is None:
                raise
        if self.fallback_fn is not None:
            bars = run_with_backoff(
                lambda: self.fallback_fn(symbols),
                max_attempts=2,
                base_delay_sec=1.0,
                sleep_fn=self.sleep_fn,
            )
            return _ensure_unadjusted(bars, source="baostock")
        return []


def _ensure_unadjusted(bars: List[Dict[str, Any]], source: str) -> List[Dict[str, Any]]:
    out: List[Dict[str, Any]] = []
    for b in bars:
        item = dict(b)
        item["adjusted"] = False
        item.setdefault("timeframe", "1m")
        item.setdefault("source", source)
        out.append(item)
    return out
