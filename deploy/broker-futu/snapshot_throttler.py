"""Batch snapshot throttler honoring Futu's 400-symbol batch & 60 calls / 30s limit."""

from __future__ import annotations

from collections import deque
import time
from typing import Callable, Deque, Iterable, List, Optional, Sequence, TypeVar

T = TypeVar("T")


class SnapshotThrottler:
    """Chunks symbol lists into batches <= 400 and enforces a sliding 60-calls / 30s rate cap."""

    def __init__(
        self,
        max_batch: int = 400,
        max_calls: int = 60,
        window_sec: float = 30.0,
        clock_fn: Optional[Callable[[], float]] = None,
        sleep_fn: Optional[Callable[[float], None]] = None,
    ) -> None:
        self.max_batch = max_batch
        self.max_calls = max_calls
        self.window_sec = window_sec
        self._now = clock_fn or time.monotonic
        self._sleep = sleep_fn or time.sleep
        self._calls: Deque[float] = deque()

    def chunk_symbols(self, symbols: Sequence[str]) -> List[List[str]]:
        clean = [s.strip().upper() for s in symbols if s and s.strip()]
        return [clean[i : i + self.max_batch] for i in range(0, len(clean), self.max_batch)]

    def acquire(self) -> float:
        """Waits if needed until sliding window has capacity. Returns sleep duration incurred."""
        slept = 0.0
        while True:
            now = self._now()
            cutoff = now - self.window_sec
            while self._calls and self._calls[0] <= cutoff:
                self._calls.popleft()
            if len(self._calls) < self.max_calls:
                self._calls.append(now)
                return slept
            wait_for = max(0.01, (self._calls[0] + self.window_sec) - now)
            self._sleep(wait_for)
            slept += wait_for

    def fetch_all(self, symbols: Sequence[str], fetcher: Callable[[List[str]], Iterable[T]]) -> List[T]:
        results: List[T] = []
        for batch in self.chunk_symbols(symbols):
            self.acquire()
            results.extend(fetcher(batch))
        return results
