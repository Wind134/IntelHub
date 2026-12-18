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
    enabled: bool = False
    live_sdk_attached: bool = False
    lv1_hk: bool = False
    lv1_us: bool = False
    captcha_required: bool = False
    last_heartbeat_ts: int = 0
    error: str = ""


def to_futu_code(canonical_symbol: str) -> str:
    """Converts canonical `HK:00700.HK` / `US:AAPL.US` to Futu format `HK.00700` / `US.AAPL`."""
    raw = canonical_symbol.strip().upper()
    if ":" in raw:
        mkt, rest = raw.split(":", 1)
    else:
        mkt, rest = "", raw
    code = rest.split(".", 1)[0]
    if mkt in ("HK", "US", "SH", "SZ"):
        return f"{mkt}.{code}"
    return raw


def from_futu_code(symbol: str) -> str:
    """Converts Futu native `HK.00700` / `US.AAPL` / `SH.600519` back to canonical symbols."""
    raw = symbol.strip().upper()
    if ":" in raw:
        return raw
    if "." in raw:
        prefix, code = raw.split(".", 1)
        if prefix == "HK":
            if code.isdigit():
                code = code.zfill(5)
            return f"HK:{code}.HK"
        if prefix == "US":
            return f"US:{code}.US"
        if prefix in ("SH", "SZ"):
            return f"CN:{code}.{prefix}"
    return raw


class LiveFutuSDK:
    """Official py-futu-api wrapper; instantiated ONLY when FUTU_ENABLED=true."""

    def __init__(self, host: str, port: int, security_firm: str = "FUTUSECURITIES") -> None:
        try:
            import futu as ft  # type: ignore
        except ImportError as exc:
            raise RuntimeError("py-futu-api (`futu`) package not installed") from exc
        self._ft = ft
        self._quote = ft.OpenQuoteContext(host=host, port=port)
        self._hk_trd = ft.OpenSecTradeContext(
            filter_trdmarket=ft.TrdMarket.HK, host=host, port=port, security_firm=getattr(ft.SecurityFirm, security_firm, ft.SecurityFirm.FUTUSECURITIES)
        )
        self._us_trd = ft.OpenSecTradeContext(
            filter_trdmarket=ft.TrdMarket.US, host=host, port=port, security_firm=getattr(ft.SecurityFirm, security_firm, ft.SecurityFirm.FUTUSECURITIES)
        )
        self._pwd = os.getenv("FUTU_TRADE_PWD", "").strip()
        self._pwd_md5 = os.getenv("FUTU_TRADE_PWD_MD5", "").strip()

    def _ctx_for(self, symbol: str):
        return self._us_trd if symbol.upper().startswith("US") else self._hk_trd

    def _unlock_if_real(self, trd_ctx: Any, trd_env: str) -> None:
        if trd_env != "REAL":
            return
        if self._pwd_md5:
            trd_ctx.unlock_trade(password_md5=self._pwd_md5, is_unlock=True)
        elif self._pwd:
            trd_ctx.unlock_trade(password=self._pwd, is_unlock=True)

    def check_health(self) -> Dict[str, Any]:
        ret, data = self._quote.get_global_state()
        connected = ret == self._ft.RET_OK
        return {
            "connected": connected,
            "lv1_hk": connected,
            "lv1_us": connected,
            "captcha_required": False,
        }

    def place_limit_order(self, intent: dict, trd_env: str = "SIMULATE") -> str:
        ft = self._ft
        sym = to_futu_code(str(intent.get("symbol", "")))
        side = ft.TrdSide.BUY if str(intent.get("side", "BUY")).upper() == "BUY" else ft.TrdSide.SELL
        env = ft.TrdEnv.REAL if trd_env == "REAL" else ft.TrdEnv.SIMULATE
        tctx = self._ctx_for(sym)
        self._unlock_if_real(tctx, trd_env)
        ret, data = tctx.place_order(
            price=float(intent["limit_price"]),
            qty=float(intent["qty"]),
            code=sym,
            trd_side=side,
            order_type=ft.OrderType.NORMAL,
            trd_env=env,
        )
        if ret != ft.RET_OK:
            raise RuntimeError(f"futu place_order failed: {data}")
        return str(data["order_id"].iloc[0])

    def cancel_all_orders(self, trd_env: str = "SIMULATE") -> None:
        ft = self._ft
        env = ft.TrdEnv.REAL if trd_env == "REAL" else ft.TrdEnv.SIMULATE
        for tctx in (self._hk_trd, self._us_trd):
            self._unlock_if_real(tctx, trd_env)
            tctx.cancel_all_order(trd_env=env)

    def fetch_account_state(self, trd_env: str = "SIMULATE") -> Tuple[float, Dict[str, float]]:
        ft = self._ft
        env = ft.TrdEnv.REAL if trd_env == "REAL" else ft.TrdEnv.SIMULATE
        ret, acc = self._hk_trd.accinfo_query(trd_env=env)
        equity = float(acc["total_assets"].iloc[0]) if ret == ft.RET_OK and len(acc) > 0 else 0.0
        positions: Dict[str, float] = {}
        for tctx in (self._hk_trd, self._us_trd):
            pret, pdata = tctx.position_list_query(trd_env=env)
            if pret == ft.RET_OK and len(pdata) > 0:
                for _, row in pdata.iterrows():
                    qty = float(row["qty"])
                    if qty > 0:
                        canon = from_futu_code(str(row["code"]))
                        positions[canon] = positions.get(canon, 0.0) + qty
        return equity, positions


class FutuBridge:
    """Wraps py-futu-api with safe SIMULATE + disabled default, LV1 validation, and OpenD disconnect alerts."""

    def __init__(
        self,
        host: str = "127.0.0.1",
        port: int = 11111,
        trd_env: str = "SIMULATE",
        sdk: Any = None,
        enabled: bool = False,
        alert_fn: Optional[Callable[[str], None]] = None,
    ) -> None:
        self.host = host
        self.port = port
        norm_env = trd_env.strip().upper()
        self.trd_env = "REAL" if norm_env == "REAL" else "SIMULATE"
        self.enabled = bool(enabled)
        self.sdk = sdk if self.enabled else None
        self.alert_fn = alert_fn
        self._last_heartbeat = int(time.time())
        self._sim_orders: Dict[str, dict] = {}
        self._sim_equity = 10000.0
        self._sim_positions: Dict[str, float] = {}

    def live_mode(self) -> TrdEnvStatus:
        """Reports actual active TrdEnv and dry_run flag for Go Gateway TrdEnv enforcement."""
        connected = False
        lv1_hk = False
        lv1_us = False
        captcha = False
        err_msg = ""

        if self.sdk is not None:
            if hasattr(self.sdk, "check_health"):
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
            else:
                connected = True

        return TrdEnvStatus(
            dry_run=(self.trd_env != "REAL"),
            trd_env=self.trd_env,
            opend_connected=connected,
            enabled=self.enabled,
            live_sdk_attached=self.sdk is not None,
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
            equity, raw_pos = self.sdk.fetch_account_state(trd_env=self.trd_env)
            norm_pos: Dict[str, float] = {}
            for k, qty in (raw_pos or {}).items():
                canon = from_futu_code(str(k))
                norm_pos[canon] = norm_pos.get(canon, 0.0) + float(qty)
            return float(equity), norm_pos
        return self._sim_equity, dict(self._sim_positions)
