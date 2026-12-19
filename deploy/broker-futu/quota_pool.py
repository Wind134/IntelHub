"""300-slot Futu live subscription pool with 60s unsubscribe cooldown guard."""

from __future__ import annotations

from collections import OrderedDict
from dataclasses import dataclass, field
import threading
import time
from typing import Callable, Dict, Iterable, List, Optional, Tuple


class QuotaExhaustedError(RuntimeError):
    """Raised when both cooldown buffer and evictable LRU slots cannot free a slot safely."""


@dataclass
class QuotaStatus:
    total_limit: int
    pinned: int
    dynamic: int
    cooldown: int
    available_effective: int


class QuotaPool:
    """Manages Futu's 300 real-time SubType.K_1M slots across pinned, LRU dynamic, and 60s cooldown pools."""

    def __init__(
        self,
        max_total: int = 300,
        pinned_cap: int = 60,
        dynamic_cap: int = 180,
        cooldown_cap: int = 60,
        cooldown_sec: float = 60.0,
        clock_fn: Optional[Callable[[], float]] = None,
    ) -> None:
        if pinned_cap + dynamic_cap + cooldown_cap > max_total:
            raise ValueError("pinned_cap + dynamic_cap + cooldown_cap must not exceed max_total")
        self.max_total = max_total
        self.pinned_cap = pinned_cap
        self.dynamic_cap = dynamic_cap
        self.cooldown_cap = cooldown_cap
        self.cooldown_sec = cooldown_sec
        self._now = clock_fn or time.monotonic
        self._lock = threading.RLock()
        self._pinned: OrderedDict[str, float] = OrderedDict()
        self._dynamic: OrderedDict[str, float] = OrderedDict()
        # symbol -> release_ready_monotonic_ts
        self._cooldown: Dict[str, float] = {}

    def sweep_cooldown(self) -> List[str]:
        """Removes symbols whose 60s unsubscribe cooldown has expired."""
        with self._lock:
            now = self._now()
            expired = [sym for sym, ready_at in self._cooldown.items() if now >= ready_at]
            for sym in expired:
                del self._cooldown[sym]
            return expired

    def active_slots_used(self) -> int:
        with self._lock:
            self.sweep_cooldown()
            return len(self._pinned) + len(self._dynamic) + len(self._cooldown)

    def status(self) -> QuotaStatus:
        with self._lock:
            self.sweep_cooldown()
            used = len(self._pinned) + len(self._dynamic) + len(self._cooldown)
            return QuotaStatus(
                total_limit=self.max_total,
                pinned=len(self._pinned),
                dynamic=len(self._dynamic),
                cooldown=len(self._cooldown),
                available_effective=max(0, self.max_total - used),
            )

    def subscribe(self, symbols: Iterable[str], pinned: bool = False) -> Tuple[List[str], List[str]]:
        """
        Ensures symbols are subscribed (K_1M only: 1 symbol = 1 slot).
        Returns (newly_subscribed, evicted_to_cooldown).
        """
        with self._lock:
            self.sweep_cooldown()
            added: List[str] = []
            evicted: List[str] = []
            now = self._now()

            for raw in symbols:
                sym = raw.strip().upper()
                if not sym:
                    continue

                if sym in self._pinned:
                    self._pinned.move_to_end(sym)
                    self._pinned[sym] = now
                    continue

                if sym in self._dynamic:
                    if pinned and len(self._pinned) < self.pinned_cap:
                        del self._dynamic[sym]
                        self._pinned[sym] = now
                    else:
                        self._dynamic.move_to_end(sym)
                        self._dynamic[sym] = now
                    continue

                # Re-activating a cooling symbol reclaims its already-held Futu slot with zero net increase.
                if sym in self._cooldown:
                    del self._cooldown[sym]
                    if pinned and len(self._pinned) < self.pinned_cap:
                        self._pinned[sym] = now
                    else:
                        self._dynamic[sym] = now
                    added.append(sym)
                    continue

                if pinned:
                    if len(self._pinned) >= self.pinned_cap:
                        raise QuotaExhaustedError(f"pinned pool full ({self.pinned_cap})")
                    if self.active_slots_used() >= self.max_total:
                        evicted.append(self._evict_dynamic(now))
                    self._pinned[sym] = now
                    added.append(sym)
                    continue

                # Dynamic LRU admission
                while len(self._dynamic) >= self.dynamic_cap or self.active_slots_used() >= self.max_total:
                    evicted.append(self._evict_dynamic(now))
                self._dynamic[sym] = now
                added.append(sym)

            return added, evicted

    def _evict_dynamic(self, now: float) -> str:
        self.sweep_cooldown()
        if not self._dynamic:
            raise QuotaExhaustedError("no dynamic LRU symbols available to evict")
        if len(self._cooldown) >= self.cooldown_cap and self.active_slots_used() >= self.max_total:
            raise QuotaExhaustedError(
                f"unsubscribe cooldown buffer full ({len(self._cooldown)}/{self.cooldown_cap}); wait 60s"
            )
        victim, _ = self._dynamic.popitem(last=False)
        self._cooldown[victim] = now + self.cooldown_sec
        return victim

    def is_subscribed(self, symbol: str) -> bool:
        with self._lock:
            sym = symbol.strip().upper()
            return sym in self._pinned or sym in self._dynamic
