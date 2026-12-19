"""Loopback HTTP sidecar bridging Go Gateway and Eastmoney miniQMT (default disabled)."""

from __future__ import annotations

from dataclasses import asdict
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import hmac
import json
import os
import sys
from typing import Any, Dict, Optional
from urllib.parse import unquote

from qmt_client import LiveQmtSDK, QmtBridge


def create_server(
    host: str = "127.0.0.1",
    port: int = 18821,
    bridge: Optional[QmtBridge] = None,
    bearer_token: Optional[str] = None,
) -> ThreadingHTTPServer:
    if bridge is None:
        enabled = os.getenv("QMT_ENABLED", "false").strip().lower() == "true"
        sdk = (
            LiveQmtSDK(
                qmt_path=os.getenv("QMT_USERDATA_PATH", ""),
                account_id=os.getenv("QMT_ACCOUNT_ID", ""),
            )
            if enabled
            else None
        )
        bridge = QmtBridge(trd_env=os.getenv("QMT_TRD_ENV", "SIMULATE"), sdk=sdk, enabled=enabled)
    token = (os.getenv("BROKER_QMT_TOKEN", "") if bearer_token is None else bearer_token).strip()
    if bridge.enabled and not token:
        raise ValueError("BROKER_QMT_TOKEN must be set when QMT_ENABLED=true")

    class Handler(BaseHTTPRequestHandler):
        def _authorized(self) -> bool:
            if not token:
                return False
            hdr = self.headers.get("Authorization", "")
            return hmac.compare_digest(hdr.encode("utf-8"), f"Bearer {token}".encode("utf-8"))

        def _send_json(self, code: int, payload: Any) -> None:
            raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def log_message(self, format: str, *args: Any) -> None:  # pragma: no cover
            sys.stderr.write(f"[broker-qmt] {format % args}\n")

        def do_GET(self) -> None:
            if self.path == "/health":
                st = bridge.live_mode()
                self._send_json(200, {"ok": st.connected if st.enabled else True, "trd_env": asdict(st)})
                return
            if not self._authorized():
                self._send_json(401, {"error": "unauthorized"})
                return
            if self.path == "/trd-env":
                self._send_json(200, asdict(bridge.live_mode()))
                return
            if self.path == "/account/state":
                try:
                    eq, pos = bridge.fetch_account_state()
                    self._send_json(200, {"equity": eq, "positions": pos})
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return
            if self.path.startswith("/orders/"):
                oid = unquote(self.path[len("/orders/"):]).strip()
                if not oid:
                    self._send_json(400, {"error": "missing order id"})
                    return
                try:
                    self._send_json(200, bridge.fetch_order_status(oid))
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return
            self._send_json(404, {"error": "not found"})

        def do_POST(self) -> None:
            if not self._authorized():
                self._send_json(401, {"error": "unauthorized"})
                return
            length = int(self.headers.get("Content-Length", "0") or 0)
            body: Dict[str, Any] = json.loads(self.rfile.read(min(length, 1 << 20)).decode("utf-8")) if length > 0 else {}
            if self.path == "/orders/limit":
                try:
                    oid = bridge.submit_limit_order(body)
                    self._send_json(200, {"broker_order_id": oid})
                except ValueError as exc:
                    self._send_json(409, {"error": str(exc)})
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return
            if self.path == "/orders/cancel-all":
                try:
                    bridge.cancel_all_orders()
                    self._send_json(200, {"ok": True})
                except Exception as exc:
                    self._send_json(502, {"error": str(exc)})
                return
            self._send_json(404, {"error": "not found"})

    return ThreadingHTTPServer((host, port), Handler)


if __name__ == "__main__":  # pragma: no cover
    create_server(
        host=os.getenv("BROKER_QMT_HOST", "127.0.0.1"),
        port=int(os.getenv("BROKER_QMT_PORT", "18821")),
    ).serve_forever()
