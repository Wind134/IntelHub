"""miniQMT (xtquant) wrapper for Eastmoney A-share accounts, gated OFF by default."""

from __future__ import annotations

from dataclasses import dataclass
import os
import time
from typing import Any, Dict, Tuple


@dataclass
class QmtTrdEnvStatus:
    dry_run: bool
    trd_env: str  # SIMULATE | REAL
    enabled: bool = False
    connected: bool = True
    error: str = ""


def to_qmt_code(canonical_symbol: str) -> str:
    """Normalizes `CN:600519.SH` to QMT code `600519.SH`."""
    raw = canonical_symbol.strip().upper()
    return raw.split(":", 1)[1] if ":" in raw else raw


class LiveQmtSDK:
    """Official xtquant.xttrader wrapper; instantiated ONLY when QMT_ENABLED=true."""

    def __init__(self, qmt_path: str, account_id: str, session_id: int = 88001) -> None:
        try:
            from xtquant.xttrader import XtQuantTrader  # type: ignore
            from xtquant.xttype import StockAccount  # type: ignore
            from xtquant import xtconstant  # type: ignore
        except ImportError as exc:
            raise RuntimeError("xtquant SDK not installed (requires miniQMT client runtime)") from exc
        if not qmt_path or not account_id:
            raise ValueError("QMT_USERDATA_PATH and QMT_ACCOUNT_ID must be set when QMT_ENABLED=true")
        self._const = xtconstant
        self._acc = StockAccount(account_id)
        self._trader = XtQuantTrader(qmt_path, session_id)
        self._trader.start()
        res = self._trader.connect()
        if res != 0:
            raise RuntimeError(f"XtQuantTrader connect failed code={res}")
        sub_res = self._trader.subscribe(self._acc)
        if sub_res != 0:
            raise RuntimeError(f"XtQuantTrader account subscribe failed code={sub_res}")

    def place_limit_order(self, intent: dict) -> str:
        code = to_qmt_code(str(intent.get("symbol", "")))
        side = (
            self._const.STOCK_BUY
            if str(intent.get("side", "BUY")).upper() == "BUY"
            else self._const.STOCK_SELL
        )
        qty = int(float(intent["qty"]))
        price = float(intent["limit_price"])
        oid = self._trader.order_stock(
            self._acc, code, side, qty, self._const.FIX_PRICE, price, "intelhub", str(intent.get("intent_id", ""))
        )
        if oid <= 0:
            raise RuntimeError(f"QMT order_stock rejected oid={oid}")
        return f"QMT-{oid}"

    def cancel_all_orders(self) -> None:
        orders = self._trader.query_stock_orders(self._acc, cancelable_only=True) or []
        for o in orders:
            self._trader.cancel_order_stock(self._acc, o.order_id)

    def fetch_account_state(self) -> Tuple[float, Dict[str, float]]:
        asset = self._trader.query_stock_asset(self._acc)
        equity = float(asset.total_asset) if asset else 0.0
        positions: Dict[str, float] = {}
        for pos in self._trader.query_stock_positions(self._acc) or []:
            if pos.volume > 0:
                positions[f"CN:{pos.stock_code}"] = float(pos.volume)
        return equity, positions


class QmtBridge:
    """Eastmoney miniQMT bridge; defaults to enabled=False and SIMULATE shadow ledger."""

    def __init__(
        self,
        trd_env: str = "SIMULATE",
        sdk: Any = None,
        enabled: bool = False,
    ) -> None:
        norm = trd_env.strip().upper()
        self.trd_env = "REAL" if norm == "REAL" else "SIMULATE"
        self.enabled = bool(enabled)
        self.sdk = sdk if self.enabled else None
        self._sim_equity = 100000.0
        self._sim_positions: Dict[str, float] = {}
        self._sim_orders: Dict[str, dict] = {}

    def live_mode(self) -> QmtTrdEnvStatus:
        return QmtTrdEnvStatus(
            dry_run=(self.trd_env != "REAL"),
            trd_env=self.trd_env,
            enabled=self.enabled,
            connected=(self.sdk is not None),
        )

    def submit_limit_order(self, intent: dict) -> str:
        expected_env = str(intent.get("expected_trd_env", "")).strip().upper()
        if expected_env and expected_env != self.trd_env:
            raise ValueError(f"TrdEnv mismatch: qmt={self.trd_env} intent={expected_env}")
        if self.sdk is not None:
            return str(self.sdk.place_limit_order(intent))
        sym = str(intent.get("symbol", "")).upper()
        qty = float(intent.get("qty", 0.0))
        if str(intent.get("side", "BUY")).upper() == "BUY":
            self._sim_positions[sym] = self._sim_positions.get(sym, 0.0) + qty
        else:
            rem = self._sim_positions.get(sym, 0.0) - qty
            if rem <= 1e-8:
                self._sim_positions.pop(sym, None)
            else:
                self._sim_positions[sym] = rem
        oid = f"QMT-SIM-{intent.get('intent_id', int(time.time()))}"
        self._sim_orders[oid] = dict(intent)
        return oid

    def cancel_all_orders(self) -> None:
        if self.sdk is not None:
            self.sdk.cancel_all_orders()

    def fetch_account_state(self) -> Tuple[float, Dict[str, float]]:
        if self.sdk is not None:
            return self.sdk.fetch_account_state()
        return self._sim_equity, dict(self._sim_positions)

    def fetch_order_status(self, broker_order_id: str) -> Dict[str, Any]:
        if self.sdk is not None and hasattr(self.sdk, "fetch_order_status"):
            return self.sdk.fetch_order_status(broker_order_id)
        sim = self._sim_orders.get(broker_order_id)
        if sim is None:
            return {"broker_order_id": broker_order_id, "status": "SUBMITTED", "filled_qty": 0.0, "avg_fill_price": 0.0}
        return {
            "broker_order_id": broker_order_id,
            "status": "FILLED",
            "filled_qty": float(sim.get("qty", 0.0) or 0.0),
            "avg_fill_price": float(sim.get("limit_price") or sim.get("ref_price") or 0.0),
        }
