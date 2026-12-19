"""Loopback HTTP sidecar bridging Go Gateway and FutuOpenD / py-futu-api."""

from __future__ import annotations

from dataclasses import asdict
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import hmac
import json
import os
import signal
import sys
import time
from typing import Any, Dict, Optional
from urllib.parse import unquote

from futu_client import FutuBridge, LiveFutuSDK, SingleActiveLock
from quota_pool import QuotaExhaustedError, QuotaPool
from snapshot_throttler import SnapshotThrottler
from stop_watcher import SimulatedStopWatcher, WatchedPosition


class SidecarState:
    def __init__(
        self,
        bridge: FutuBridge,
        quota: QuotaPool,
        throttler: SnapshotThrottler,
        stop_watcher: SimulatedStopWatcher,
        bearer_token: str = "",
    ) -> None:
        self.bridge = bridge
        self.quota = quota
        self.throttler = throttler
        self.stop_watcher = stop_watcher
        self.bearer_token = bearer_token.strip()


def make_handler(state: SidecarState):
    class SidecarHandler(BaseHTTPRequestHandler):
        def _authorized(self) -> bool:
            if not state.bearer_token:
                return False
            hdr = self.headers.get("Authorization", "")
            expected = f"Bearer {state.bearer_token}"
            return hmac.compare_digest(hdr.encode("utf-8"), expected.encode("utf-8"))

        def _send_json(self, code: int, payload: Any) -> None:
            raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def _read_json(self) -> Dict[str, Any]:
            length = int(self.headers.get("Content-Length", "0") or 0)
            if length <= 0:
                return {}
            raw = self.rfile.read(min(length, 1 << 20))
            return json.loads(raw.decode("utf-8"))

        def log_message(self, format: str, *args: Any) -> None:  # pragma: no cover
            sys.stderr.write(f"[broker-futu] {format % args}\n")

        def do_GET(self) -> None:
            if self.path == "/health":
                st = state.bridge.live_mode()
                self._send_json(
                    200,
                    {
                        "ok": (st.opend_connected and not st.captcha_required) if st.enabled else True,
                        "trd_env": asdict(st),
                        "quota": asdict(state.quota.status()),
                        "watched_stops": len(state.stop_watcher.list_watched()),
                    },
                )
                return

            if not self._authorized():
                self._send_json(401, {"error": "unauthorized"})
                return

            if self.path == "/trd-env":
                self._send_json(200, asdict(state.bridge.live_mode()))
                return

            if self.path == "/account/state":
                try:
                    equity, positions = state.bridge.fetch_account_state()
                    self._send_json(200, {"equity": equity, "positions": positions})
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return

            if self.path.startswith("/orders/"):
                oid = unquote(self.path[len("/orders/"):]).strip()
                if not oid:
                    self._send_json(400, {"error": "missing order id"})
                    return
                try:
                    self._send_json(200, state.bridge.fetch_order_status(oid))
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return

            self._send_json(404, {"error": "not found"})

        def do_POST(self) -> None:
            if not self._authorized():
                self._send_json(401, {"error": "unauthorized"})
                return

            try:
                body = self._read_json()
            except Exception as exc:
                self._send_json(400, {"error": f"invalid json: {exc}"})
                return

            if self.path == "/orders/limit":
                try:
                    oid = state.bridge.submit_limit_order(body)
                    if state.bridge.trd_env == "SIMULATE" and str(body.get("side", "")).upper() == "BUY":
                        stop_loss = float(body.get("stop_loss") or 0)
                        if stop_loss > 0:
                            state.stop_watcher.register(
                                WatchedPosition(
                                    symbol=str(body.get("symbol", "")),
                                    qty=float(body.get("qty", 0)),
                                    stop_loss=stop_loss,
                                    trailing_pct=1.5,
                                    high_water=float(body.get("limit_price") or body.get("ref_price") or stop_loss),
                                )
                            )
                    self._send_json(200, {"broker_order_id": oid})
                except ValueError as exc:
                    self._send_json(409, {"error": str(exc)})
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return

            if self.path == "/orders/cancel-all":
                try:
                    state.bridge.cancel_all_orders()
                    self._send_json(200, {"ok": True})
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return

            if self.path == "/subscribe":
                symbols = body.get("symbols") or []
                pinned = bool(body.get("pinned", False))
                try:
                    added, evicted = state.quota.subscribe(symbols, pinned=pinned)
                    sync_res = state.bridge.sync_subscriptions(added, evicted)
                    self._send_json(
                        200,
                        {"added": added, "evicted": evicted, "sync": sync_res, "quota": asdict(state.quota.status())},
                    )
                except QuotaExhaustedError as exc:
                    self._send_json(429, {"error": str(exc)})
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return

            if self.path == "/bars/tick":
                sym = str(body.get("symbol", ""))
                close_px = float(body.get("close", 0.0) or 0.0)
                triggered_orders = []

                def _exit(pos: WatchedPosition, px: float, reason: str) -> None:
                    oid = state.bridge.submit_limit_order(
                        {
                            "intent_id": f"SIM-STOP-{pos.symbol}-{int(time.time() * 1000)}",
                            "symbol": pos.symbol,
                            "side": "SELL",
                            "qty": pos.qty,
                            "limit_price": px * 0.995,
                            "expected_trd_env": "SIMULATE",
                        }
                    )
                    triggered_orders.append({"order_id": oid, "symbol": pos.symbol, "reason": reason})

                try:
                    fired = state.stop_watcher.on_bar_close(sym, close_px, _exit)
                    self._send_json(200, {"triggered": fired, "orders": triggered_orders})
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return

            self._send_json(404, {"error": "not found"})

    return SidecarHandler


def create_server(
    host: str = "127.0.0.1",
    port: int = 18820,
    state: Optional[SidecarState] = None,
) -> ThreadingHTTPServer:
    if state is None:
        enabled = os.getenv("FUTU_ENABLED", "false").strip().lower() == "true"
        token = os.getenv("BROKER_FUTU_TOKEN", "").strip()
        if enabled and not token:
            raise ValueError("BROKER_FUTU_TOKEN must be set when FUTU_ENABLED=true")
        opend_host = os.getenv("OPEND_HOST", "127.0.0.1")
        opend_port = int(os.getenv("OPEND_PORT", "11111"))
        sdk = LiveFutuSDK(opend_host, opend_port) if enabled else None
        if sdk is not None:
            hub_url = os.getenv("INTEL_HUB_URL", "").strip()
            hub_token = os.getenv("INTEL_HUB_API_TOKEN", "").strip()
            if hub_url:
                sdk.attach_kline_pusher(hub_url, hub_token)
        state = SidecarState(
            bridge=FutuBridge(
                host=opend_host,
                port=opend_port,
                trd_env=os.getenv("FUTU_TRD_ENV", "SIMULATE"),
                sdk=sdk,
                enabled=enabled,
            ),
            quota=QuotaPool(),
            throttler=SnapshotThrottler(),
            stop_watcher=SimulatedStopWatcher(),
            bearer_token=token,
        )
    return ThreadingHTTPServer((host, port), make_handler(state))


def main() -> None:  # pragma: no cover
    lock_path = os.getenv("BROKER_FUTU_LOCK", os.path.expanduser("~/.hermes/intel/broker-futu.lock"))
    lock = SingleActiveLock(lock_path)
    lock.acquire()
    srv = create_server(
        host=os.getenv("BROKER_FUTU_HOST", "127.0.0.1"),
        port=int(os.getenv("BROKER_FUTU_PORT", "18820")),
    )

    def _shutdown(*_args: Any) -> None:
        srv.shutdown()
        lock.release()
        sys.exit(0)

    signal.signal(signal.SIGINT, _shutdown)
    signal.signal(signal.SIGTERM, _shutdown)
    try:
        srv.serve_forever()
    finally:
        lock.release()


if __name__ == "__main__":  # pragma: no cover
    main()
