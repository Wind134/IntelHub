"""Active stop-loss / trailing-stop watcher for Futu TrdEnv.SIMULATE on closed 1m bars."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Callable, Dict, List


@dataclass
class WatchedPosition:
    symbol: str
    qty: float
    stop_loss: float
    trailing_pct: float = 0.0
    high_water: float = 0.0
    triggered: bool = False


class SimulatedStopWatcher:
    """Evaluates closed 1m bar closes against fixed & trailing stops for TrdEnv.SIMULATE."""

    def __init__(self) -> None:
        self._watched: Dict[str, WatchedPosition] = {}

    def register(self, pos: WatchedPosition) -> None:
        sym = pos.symbol.strip().upper()
        if pos.high_water <= 0:
            pos.high_water = pos.stop_loss
        pos.symbol = sym
        self._watched[sym] = pos

    def remove(self, symbol: str) -> None:
        self._watched.pop(symbol.strip().upper(), None)

    def list_watched(self) -> List[WatchedPosition]:
        return list(self._watched.values())

    def on_bar_close(
        self,
        symbol: str,
        close_price: float,
        on_trigger: Callable[[WatchedPosition, float, str], None],
    ) -> bool:
        sym = symbol.strip().upper()
        pos = self._watched.get(sym)
        if pos is None or pos.triggered or close_price <= 0:
            return False

        if close_price > pos.high_water:
            pos.high_water = close_price
            if pos.trailing_pct > 0:
                candidate = pos.high_water * (1.0 - pos.trailing_pct / 100.0)
                if candidate > pos.stop_loss:
                    pos.stop_loss = candidate

        if pos.stop_loss > 0 and close_price <= pos.stop_loss:
            pos.triggered = True
            on_trigger(
                pos,
                close_price,
                f"sim stop-loss triggered: close={close_price:.4f} <= stop={pos.stop_loss:.4f}",
            )
            return True
        return False
