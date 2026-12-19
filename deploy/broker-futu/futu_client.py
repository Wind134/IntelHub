"""Futu OpenD wrapper: single-active host lock, LV1 check, real-time TrdEnv check & execution."""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime, timedelta, timezone
import json
import os
import sys
import time
from typing import Any, Callable, Dict, List, Optional, Tuple
from urllib import request

try:
    from zoneinfo import ZoneInfo
except ImportError:  # pragma: no cover
    ZoneInfo = None  # type: ignore


def _load_tz(name: str, fallback_hours: int):
    if ZoneInfo is not None:
        try:
            return ZoneInfo(name)
        except Exception:
            pass
    return timezone(timedelta(hours=fallback_hours))


_TZ_HK = _load_tz("Asia/Hong_Kong", 8)
_TZ_US = _load_tz("America/New_York", -5)


def parse_futu_time_ms(symbol: str, time_key: str) -> int:
    """Parses Futu market-local time_key (`YYYY-MM-DD HH:MM:SS`) to UTC epoch milliseconds."""
    dt = datetime.strptime(time_key[:19], "%Y-%m-%d %H:%M:%S")
    tz = _TZ_US if symbol.strip().upper().startswith("US") else _TZ_HK
    return int(dt.replace(tzinfo=tz).timestamp() * 1000)

try:
    import fcntl  # type: ignore
except ImportError:  # pragma: no cover - Windows
    fcntl = None  # type: ignore


def _pid_is_alive(pid: int) -> bool:
    if pid <= 0:
        return False
    if os.name == "nt":
        import ctypes
        PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
        STILL_ACTIVE = 259
        handle = ctypes.windll.kernel32.OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, False, pid)
        if not handle:
            return False
        try:
            code = ctypes.c_ulong()
            if ctypes.windll.kernel32.GetExitCodeProcess(handle, ctypes.byref(code)):
                return code.value == STILL_ACTIVE
            return True
        finally:
            ctypes.windll.kernel32.CloseHandle(handle)
    try:
        os.kill(pid, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True


class SingleActiveLockError(RuntimeError):
    """Raised if another broker-futu / FutuOpenD controller holds the active lock."""


class SingleActiveLock:
    """Exclusive PID + OS flock lockfile ensuring single OpenD control with dead-PID auto-recovery."""

    def __init__(self, path: str) -> None:
        self.path = path
        self._acquired = False
        self._fd: Optional[int] = None

    def _try_create(self) -> int:
        fd = os.open(self.path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        if fcntl is not None:
            try:
                fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except OSError:
                os.close(fd)
                raise SingleActiveLockError(f"broker-futu flock already held at {self.path}")
        try:
            os.write(fd, f"{os.getpid()}\n".encode("utf-8"))
        except Exception:
            os.close(fd)
            raise
        return fd

    def acquire(self) -> None:
        parent = os.path.dirname(self.path)
        if parent:
            os.makedirs(parent, exist_ok=True)
        for attempt in range(2):
            try:
                self._fd = self._try_create()
                self._acquired = True
                return
            except FileExistsError:
                try:
                    with open(self.path, "r", encoding="utf-8") as fh:
                        existing_pid = fh.read().strip()
                except OSError:
                    existing_pid = "unknown"
                if attempt == 0 and existing_pid.isdigit() and not _pid_is_alive(int(existing_pid)):
                    try:
                        os.unlink(self.path)
                        continue
                    except FileNotFoundError:
                        continue
                    except OSError:
                        pass
                raise SingleActiveLockError(
                    f"broker-futu single-active lock already held at {self.path} (pid={existing_pid})"
                )

    def release(self) -> None:
        if self._fd is not None:
            if fcntl is not None:
                try:
                    fcntl.flock(self._fd, fcntl.LOCK_UN)
                except OSError:
                    pass
            try:
                os.close(self._fd)
            except OSError:
                pass
            self._fd = None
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
        ok = ret == self._ft.RET_OK
        if not ok:
            return {"connected": False, "lv1_hk": False, "lv1_us": False, "captcha_required": False}
        if isinstance(data, dict):
            qot_ok = str(data.get("qot_logined", "")).lower() in ("true", "1")
            trd_ok = str(data.get("trd_logined", "")).lower() in ("true", "1")
            mk_hk = str(data.get("market_hk", "")).strip().upper()
            mk_us = str(data.get("market_us", "")).strip().upper()
            lv1_hk = mk_hk not in ("", "NONE", "N/A", "FALSE", "0")
            lv1_us = mk_us not in ("", "NONE", "N/A", "FALSE", "0")
            return {
                "connected": (qot_ok or trd_ok),
                "lv1_hk": lv1_hk,
                "lv1_us": lv1_us,
                "captcha_required": False,
            }
        return {"connected": True, "lv1_hk": False, "lv1_us": False, "captcha_required": False}

    def sync_subscriptions(self, added: List[str], evicted: List[str]) -> Dict[str, List[str]]:
        ft = self._ft
        sub_codes = [to_futu_code(s) for s in added if s]
        unsub_codes = [to_futu_code(s) for s in evicted if s]
        if sub_codes:
            ret, err = self._quote.subscribe(sub_codes, [ft.SubType.K_1M], subscribe_push=True)
            if ret != ft.RET_OK:
                raise RuntimeError(f"futu subscribe failed: {err}")
        if unsub_codes:
            self._quote.unsubscribe(unsub_codes, [ft.SubType.K_1M])
        return {"subscribed": sub_codes, "unsubscribed": unsub_codes}

    def attach_kline_pusher(self, hub_url: str, bearer_token: str) -> None:
        ft = self._ft
        endpoint = hub_url.rstrip("/") + "/api/v1/market/bars"

        class _BarPusher(ft.CurKlineHandlerBase):
            def on_recv_rsp(self, rsp_pb):
                ret, data = super().on_recv_rsp(rsp_pb)
                if ret != ft.RET_OK or data is None or len(data) == 0:
                    return ret, data
                bars = []
                for _, row in data.iterrows():
                    code = from_futu_code(str(row.get("code", "")))
                    t_str = str(row.get("time_key", ""))
                    if not code or not t_str:
                        continue
                    try:
                        ts_ms = parse_futu_time_ms(code, t_str)
                        bars.append({
                            "symbol": code,
                            "timeframe": "1m",
                            "close_time_ms": ts_ms,
                            "open": float(row["open"]),
                            "high": float(row["high"]),
                            "low": float(row["low"]),
                            "close": float(row["close"]),
                            "volume": float(row.get("volume", 0.0) or 0.0),
                            "turnover": float(row.get("turnover", 0.0) or 0.0),
                            "adjusted": False,
                            "source": "futu",
                        })
                    except Exception as exc:
                        sys.stderr.write(f"[broker-futu] bar parse skip: {exc}\n")
                if bars:
                    try:
                        req = request.Request(
                            endpoint,
                            data=json.dumps({"bars": bars}).encode("utf-8"),
                            method="POST",
                            headers={"Content-Type": "application/json"},
                        )
                        if bearer_token:
                            req.add_header("Authorization", f"Bearer {bearer_token}")
                        with request.urlopen(req, timeout=4.0):
                            pass
                    except Exception as exc:
                        sys.stderr.write(f"[broker-futu] bar push failed: {exc}\n")
                return ret, data

        self._quote.set_handler(_BarPusher())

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
        usd_to_hkd = float(os.getenv("FUTU_USD_TO_HKD", "7.80") or 7.80)
        equity = 0.0
        seen_acc_ids = set()
        for tctx, fx in ((self._hk_trd, 1.0), (self._us_trd, usd_to_hkd)):
            ret, acc = tctx.accinfo_query(trd_env=env)
            if ret == ft.RET_OK and len(acc) > 0:
                row = acc.iloc[0]
                acc_id = str(row.get("acc_id", "")) if hasattr(row, "get") else ""
                if acc_id and acc_id in seen_acc_ids:
                    continue
                if acc_id:
                    seen_acc_ids.add(acc_id)
                cur = str(row.get("currency", "")).upper() if hasattr(row, "get") else ""
                mult = usd_to_hkd if cur == "USD" else (1.0 if cur == "HKD" else fx)
                equity += float(row["total_assets"]) * mult
        positions: Dict[str, float] = {}
        for tctx in (self._hk_trd, self._us_trd):
            pret, pdata = tctx.position_list_query(trd_env=env)
            if pret == ft.RET_OK and len(pdata) > 0:
                for _, row in pdata.iterrows():
                    qty = float(row["qty"])
                    if qty > 0:
                        canon = from_futu_code(str(row["code"]))
                        positions[canon] = positions.get(canon, 0.0) + qty
        return round(equity, 2), positions

    def fetch_order_status(self, broker_order_id: str, trd_env: str = "SIMULATE") -> Dict[str, Any]:
        ft = self._ft
        env = ft.TrdEnv.REAL if trd_env == "REAL" else ft.TrdEnv.SIMULATE
        for tctx in (self._hk_trd, self._us_trd):
            ret, data = tctx.order_list_query(order_id=broker_order_id, trd_env=env)
            if ret == ft.RET_OK and len(data) > 0:
                row = data.iloc[0]
                raw_st = str(row.get("order_status", "")).upper()
                if "FILLED_ALL" in raw_st:
                    norm = "FILLED"
                elif "FILLED_PART" in raw_st:
                    norm = "PARTIALLY_FILLED"
                elif "CANCEL" in raw_st:
                    norm = "CANCELLED"
                elif "FAIL" in raw_st or "DISABLE" in raw_st:
                    norm = "REJECTED"
                else:
                    norm = "SUBMITTED"
                return {
                    "broker_order_id": broker_order_id,
                    "status": norm,
                    "filled_qty": float(row.get("dealt_qty", 0.0) or 0.0),
                    "avg_fill_price": float(row.get("dealt_avg_price", 0.0) or 0.0),
                }
        return {"broker_order_id": broker_order_id, "status": "SUBMITTED", "filled_qty": 0.0, "avg_fill_price": 0.0}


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
                    connected = bool(info.get("connected", False))
                    lv1_hk = bool(info.get("lv1_hk", False))
                    lv1_us = bool(info.get("lv1_us", False))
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

    def sync_subscriptions(self, added: List[str], evicted: List[str]) -> Dict[str, List[str]]:
        if self.sdk is not None and hasattr(self.sdk, "sync_subscriptions"):
            return self.sdk.sync_subscriptions(added, evicted)
        return {"subscribed": [to_futu_code(s) for s in added], "unsubscribed": [to_futu_code(s) for s in evicted]}

    def fetch_order_status(self, broker_order_id: str) -> Dict[str, Any]:
        if self.sdk is not None and hasattr(self.sdk, "fetch_order_status"):
            return self.sdk.fetch_order_status(broker_order_id, trd_env=self.trd_env)
        sim = self._sim_orders.get(broker_order_id)
        if sim is None:
            return {"broker_order_id": broker_order_id, "status": "SUBMITTED", "filled_qty": 0.0, "avg_fill_price": 0.0}
        return {
            "broker_order_id": broker_order_id,
            "status": "FILLED",
            "filled_qty": float(sim.get("qty", 0.0) or 0.0),
            "avg_fill_price": float(sim.get("limit_price") or sim.get("ref_price") or 0.0),
        }
