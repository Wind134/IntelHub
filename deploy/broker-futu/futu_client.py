"""Futu OpenD wrapper: single-active host lock, LV1 check, real-time TrdEnv check & execution."""

from __future__ import annotations

from dataclasses import dataclass, field
import os
import time
from typing import Any, Callable, Dict, List, Optional, Tuple


class SingleActiveLockError(RuntimeError):
    """Raised if another broker-futu / FutuOpenD controller holds the active lock."""


class SingleActiveLock:
    """Exclusive PID lockfile ensuring at most one broker-futu sidecar controls OpenD on this host."""

    def __init__(self, path: str) -> None:
        self.path = path
        self._acquired = False

    def acquire(self) -> None:
        parent = os.path.dirname(self.path)
        if parent:
            os.makedirs(parent, exist_ok=True)
        try:
            fd = os.open(self.path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        except FileExistsError:
            try:
                with open(self.path, "r", encoding="utf-8") as fh:
                    existing_pid = fh.read().strip()
            except OSError:
                existing_pid = "unknown"
            raise SingleActiveLockError(
                f"broker-futu single-active lock already held at {self.path} (pid={existing_pid})"
            )
        try:
            os.write(fd, f"{os.getpid()}\n".encode("utf-8"))
        finally:
            os.close(fd)
        self._acquired = True

    def release(self) -> None:
        if self._acquired:
            try:
                os.unlink(self.path)
            except FileNotFoundError:
                pass
            self._acquired = False


@dataclass
class TrdEnvStatus:
    dry_run: bool
    trd_env: str  # SIMULATE | REAL
    opend_connected: bool
    lv1_hk: bool = False
    lv1_us: bool = False
    captcha_required: bool = False
    last_heartbeat_ts: int = 0
    error: str = ""


class FutuBridge:
    """Wraps py-futu-api with safe SIMULATE default, LV1 validation, and OpenD disconnect alerts."""

    def __init__(
        self,
        host: str = "127.0.0.1",
        port: int = 11111,
        trd_env: str = "SIMULATE",
        sdk: Any = None,
        alert_fn: Optional[Callable[[str], None]] = None,
    ) -> None:
        self.host = host
        self.port = port
        norm_env = trd_env.strip().upper()
        self.trd_env = "REAL" if norm_env == "REAL" else "SIMULATE"
        self.sdk = sdk
        self.alert_fn = alert_fn
        self._last_heartbeat = int(time.time())
        self._sim_orders: Dict[str, dict] = {}
        self._sim_equity = 10000.0
        self._sim_positions: Dict[str, float] = {}

    def live_mode(self) -> TrdEnvStatus:
        """Reports actual active TrdEnv and dry_run flag for Go Gateway TrdEnv enforcement."""
        connected = True
        lv1_hk = True
        lv1_us = True
        captcha = False
        err_msg = ""

        if self.sdk is not None and hasattr(self.sdk, "check_health"):
            try:
                info = self.sdk.check_health()
                connected = bool(info.get("connected", True))
                lv1_hk = bool(info.get("lv1_hk", True))
                lv1_us = bool(info.get("lv1_us", True))
                captcha = bool(info.get("captcha_required", False))
                if not connected or captcha:
                    err_msg = "OpenD disconnected or captcha triggered"
                    if self.alert_fn:
                        self.alert_fn(err_msg)
            except Exception as exc:  # pragma: no cover - defensive
                connected = False
                err_msg = str(exc)
                if self.alert_fn:
                    self.alert_fn(f"OpenD health check error: {exc}")

        return TrdEnvStatus(
            dry_run=(self.trd_env != "REAL"),
            trd_env=self.trd_env,
            opend_connected=connected,
            lv1_hk=lv1_hk,
            lv1_us=lv1_us,
            captcha_required=captcha,
            last_heartbeat_ts=self._last_heartbeat,
            error=err_msg,
        )

    def submit_limit_order(self, intent: dict) -> str:
        expected_env = str(intent.get("expected_trd_env", "")).strip().upper()
        if expected_env and expected_env != self.trd_env:
            raise ValueError(
                f"TrdEnv mismatch: sidecar={self.trd_env} but intent expects={expected_env}"
            )
        if self.sdk is not None and hasattr(self.sdk, "place_limit_order"):
            return str(self.sdk.place_limit_order(intent, trd_env=self.trd_env))

        # Local simulation fallback when py-futu-api / OpenD is detached
        order_id = f"FUTU-SIM-{intent.get('intent_id', int(time.time()))}"
        self._sim_orders[order_id] = dict(intent)
        sym = str(intent.get("symbol", "")).upper()
        qty = float(intent.get("qty", 0.0))
        side = str(intent.get("side", "BUY")).upper()
        if side == "BUY":
            self._sim_positions[sym] = self._sim_positions.get(sym, 0.0) + qty
        elif side == "SELL":
            rem = self._sim_positions.get(sym, 0.0) - qty
            if rem <= 1e-8:
                self._sim_positions.pop(sym, None)
            else:
                self._sim_positions[sym] = rem
        return order_id

    def cancel_all_orders(self) -> None:
        if self.sdk is not None and hasattr(self.sdk, "cancel_all_orders"):
            self.sdk.cancel_all_orders(trd_env=self.trd_env)
        self._sim_orders.clear()

    def fetch_account_state(self) -> Tuple[float, Dict[str, float]]:
        if self.sdk is not None and hasattr(self.sdk, "fetch_account_state"):
            return self.sdk.fetch_account_state(trd_env=self.trd_env)
        return self._sim_equity, dict(self._sim_positions)
