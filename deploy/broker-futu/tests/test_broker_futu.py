import json
import os
import sys
import tempfile
import threading
import unittest
from urllib import request

HERE = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
if HERE not in sys.path:
    sys.path.insert(0, HERE)

from app import SidecarState, create_server
from futu_client import FutuBridge, SingleActiveLock, SingleActiveLockError
from quota_pool import QuotaExhaustedError, QuotaPool
from snapshot_throttler import SnapshotThrottler
from stop_watcher import SimulatedStopWatcher


class FakeClock:
    def __init__(self, t: float = 1000.0) -> None:
        self.t = t

    def now(self) -> float:
        return self.t

    def sleep(self, dt: float) -> None:
        self.t += dt


class BrokerFutuTests(unittest.TestCase):
    def test_quota_pool_300_slots_with_60s_cooldown_and_reclaim(self) -> None:
        clk = FakeClock()
        pool = QuotaPool(max_total=300, pinned_cap=60, dynamic_cap=180, cooldown_cap=60, cooldown_sec=60.0, clock_fn=clk.now)

        # Fill 60 pinned + 180 dynamic = 240
        pinned = [f"HK:{100+i:05d}.HK" for i in range(60)]
        dynamic = [f"US:SYM{i}.US" for i in range(180)]
        pool.subscribe(pinned, pinned=True)
        pool.subscribe(dynamic, pinned=False)
        st = pool.status()
        self.assertEqual(st.pinned, 60)
        self.assertEqual(st.dynamic, 180)
        self.assertEqual(st.cooldown, 0)

        # Rotate 60 more symbols: fills 60 cooldown slots without exceeding 300 total
        added, evicted = pool.subscribe([f"US:NEW{i}.US" for i in range(60)], pinned=False)
        self.assertEqual(len(added), 60)
        self.assertEqual(len(evicted), 60)
        st = pool.status()
        self.assertEqual(st.pinned + st.dynamic + st.cooldown, 300)

        # 61st new symbol must raise QuotaExhaustedError while cooldown buffer is saturated at 300
        with self.assertRaises(QuotaExhaustedError):
            pool.subscribe(["US:OVERFLOW.US"], pinned=False)

        # Advancing 60s expires cooldown slots and frees capacity
        clk.t += 61.0
        pool.subscribe(["US:AFTER_COOL.US"], pinned=False)
        self.assertTrue(pool.is_subscribed("US:AFTER_COOL.US"))

    def test_snapshot_throttler_400_chunk_and_30s_window(self) -> None:
        clk = FakeClock()
        th = SnapshotThrottler(max_batch=400, max_calls=60, window_sec=30.0, clock_fn=clk.now, sleep_fn=clk.sleep)
        batches = th.chunk_symbols([f"US:S{i}" for i in range(850)])
        self.assertEqual([len(b) for b in batches], [400, 400, 50])

        # 60 acquire calls fit within window with zero sleep; 61st triggers window wait
        for _ in range(60):
            self.assertEqual(th.acquire(), 0.0)
        slept = th.acquire()
        self.assertGreaterEqual(slept, 30.0)

    def test_single_active_lock_prevents_dual_opend(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            p = os.path.join(tmp, "opend.lock")
            l1 = SingleActiveLock(p)
            l2 = SingleActiveLock(p)
            l1.acquire()
            with self.assertRaises(SingleActiveLockError):
                l2.acquire()
            l1.release()
            l2.acquire()
            l2.release()

    def test_http_sidecar_trd_env_limit_and_sim_stop_watcher(self) -> None:
        alerts = []

        class MockSDK:
            def check_health(self):
                return {"connected": True, "lv1_hk": True, "lv1_us": True, "captcha_required": False}

        bridge = FutuBridge(trd_env="SIMULATE", sdk=MockSDK(), enabled=True, alert_fn=alerts.append)
        st_default_off = FutuBridge(sdk=MockSDK())
        self.assertFalse(st_default_off.enabled)
        self.assertIsNone(st_default_off.sdk)
        self.assertFalse(st_default_off.live_mode().live_sdk_attached)
        state = SidecarState(
            bridge=bridge,
            quota=QuotaPool(),
            throttler=SnapshotThrottler(),
            stop_watcher=SimulatedStopWatcher(),
            bearer_token="futu-test-tok",
        )
        srv = create_server("127.0.0.1", 0, state=state)
        port = srv.server_address[1]
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        try:
            def call(method, path, body=None):
                data = json.dumps(body).encode("utf-8") if body is not None else None
                req = request.Request(f"http://127.0.0.1:{port}{path}", data=data, method=method)
                req.add_header("Authorization", "Bearer futu-test-tok")
                if body is not None:
                    req.add_header("Content-Type", "application/json")
                with request.urlopen(req, timeout=5) as resp:
                    return resp.status, json.loads(resp.read().decode("utf-8"))

            code, env = call("GET", "/trd-env")
            self.assertEqual(code, 200)
            self.assertTrue(env["dry_run"])
            self.assertEqual(env["trd_env"], "SIMULATE")

            code, ord_res = call(
                "POST",
                "/orders/limit",
                {
                    "intent_id": "INT-1",
                    "symbol": "HK:00700.HK",
                    "side": "BUY",
                    "qty": 100,
                    "limit_price": 400.0,
                    "stop_loss": 388.0,
                    "expected_trd_env": "SIMULATE",
                },
            )
            self.assertEqual(code, 200)
            self.assertTrue(ord_res["broker_order_id"].startswith("FUTU-SIM-"))

            # Bar close hits stop loss -> simulated exit triggered
            code, tick_res = call("POST", "/bars/tick", {"symbol": "HK:00700.HK", "close": 385.0})
            self.assertEqual(code, 200)
            self.assertTrue(tick_res["triggered"])
            self.assertEqual(len(tick_res["orders"]), 1)
        finally:
            srv.shutdown()
            srv.server_close()


if __name__ == "__main__":
    unittest.main()
