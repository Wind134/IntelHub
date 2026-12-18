import json
import os
import sys
import threading
import unittest
from urllib import request

HERE = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
if HERE not in sys.path:
    sys.path.insert(0, HERE)

from app import create_server
from qmt_client import QmtBridge, to_qmt_code


class BrokerQmtTests(unittest.TestCase):
    def test_default_disabled_and_http_contract(self) -> None:
        self.assertEqual(to_qmt_code("CN:600519.SH"), "600519.SH")
        bridge = QmtBridge(trd_env="SIMULATE", sdk=object())
        self.assertFalse(bridge.enabled)
        self.assertIsNone(bridge.sdk)

        srv = create_server("127.0.0.1", 0, bridge=bridge, bearer_token="qmt-tok")
        port = srv.server_address[1]
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        try:
            def call(method, path, body=None):
                data = json.dumps(body).encode("utf-8") if body is not None else None
                req = request.Request(f"http://127.0.0.1:{port}{path}", data=data, method=method)
                req.add_header("Authorization", "Bearer qmt-tok")
                if body is not None:
                    req.add_header("Content-Type", "application/json")
                with request.urlopen(req, timeout=5) as resp:
                    return resp.status, json.loads(resp.read().decode("utf-8"))

            code, env = call("GET", "/trd-env")
            self.assertEqual(code, 200)
            self.assertTrue(env["dry_run"])
            self.assertFalse(env["enabled"])

            code, ord_res = call(
                "POST",
                "/orders/limit",
                {"intent_id": "QMT-1", "symbol": "CN:600519.SH", "side": "BUY", "qty": 100, "limit_price": 1520.0},
            )
            self.assertEqual(code, 200)
            self.assertTrue(ord_res["broker_order_id"].startswith("QMT-SIM-"))
        finally:
            srv.shutdown()
            srv.server_close()


if __name__ == "__main__":
    unittest.main()
