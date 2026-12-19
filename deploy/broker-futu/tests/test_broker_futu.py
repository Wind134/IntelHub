import json
import os
import sys
import tempfile
import threading
import unittest
from datetime import datetime, timezone
from unittest import mock
from urllib import error, request

HERE = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
if HERE not in sys.path:
    sys.path.insert(0, HERE)

from app import SidecarState, create_server
from futu_client import (
    FutuBridge,
    SingleActiveLock,
    SingleActiveLockError,
    from_futu_code,
    parse_futu_time_ms,
    to_futu_code,
)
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
        off_mode = st_default_off.live_mode()
        self.assertFalse(off_mode.live_sdk_attached)
        self.assertFalse(off_mode.opend_connected)
        self.assertFalse(off_mode.lv1_hk)
        self.assertFalse(off_mode.lv1_us)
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

    def test_futu_symbol_normalization_and_fail_closed_auth(self) -> None:
        self.assertEqual(to_futu_code("HK:00700.HK"), "HK.00700")
        self.assertEqual(from_futu_code("HK.00700"), "HK:00700.HK")
        self.assertEqual(from_futu_code("HK.700"), "HK:00700.HK")
        self.assertEqual(from_futu_code("US.AAPL"), "US:AAPL.US")
        self.assertEqual(from_futu_code("SH.600519"), "CN:600519.SH")
        self.assertEqual(from_futu_code("SZ.300750"), "CN:300750.SZ")

        class FakeStateSDK:
            def fetch_account_state(self, trd_env="SIMULATE"):
                return 25000.0, {"HK.00700": 100.0, "US.AAPL": 5.0}

        bridge = FutuBridge(trd_env="SIMULATE", sdk=FakeStateSDK(), enabled=True)
        eq, pos = bridge.fetch_account_state()
        self.assertEqual(eq, 25000.0)
        self.assertEqual(pos, {"HK:00700.HK": 100.0, "US:AAPL.US": 5.0})

        # Empty bearer_token must fail closed (401 on protected routes, /health still accessible)
        off_bridge = FutuBridge(enabled=False)
        state = SidecarState(
            bridge=off_bridge,
            quota=QuotaPool(),
            throttler=SnapshotThrottler(),
            stop_watcher=SimulatedStopWatcher(),
            bearer_token="",
        )
        srv = create_server("127.0.0.1", 0, state=state)
        port = srv.server_address[1]
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        try:
            with request.urlopen(f"http://127.0.0.1:{port}/health", timeout=5) as resp:
                self.assertEqual(resp.status, 200)
                h = json.loads(resp.read().decode("utf-8"))
                self.assertTrue(h["ok"])
                self.assertFalse(h["trd_env"]["opend_connected"])

            with self.assertRaises(error.HTTPError) as ctx:
                request.urlopen(f"http://127.0.0.1:{port}/trd-env", timeout=5)
            self.assertEqual(ctx.exception.code, 401)
            ctx.exception.close()

            req = request.Request(
                f"http://127.0.0.1:{port}/orders/limit",
                data=b'{"symbol":"HK:00700.HK","qty":100,"limit_price":400}',
                method="POST",
                headers={"Content-Type": "application/json"},
            )
            with self.assertRaises(error.HTTPError) as ctx2:
                request.urlopen(req, timeout=5)
            self.assertEqual(ctx2.exception.code, 401)
            ctx2.exception.close()
        finally:
            srv.shutdown()
            srv.server_close()

    def test_pr3_stale_lock_recovery_subscribe_order_status_and_502_handling(self) -> None:
        # 1. Dead PID lockfile must auto-recover.
        with tempfile.TemporaryDirectory() as tmp:
            p = os.path.join(tmp, "stale.lock")
            with open(p, "w", encoding="utf-8") as fh:
                fh.write("99999999\n")
            lock = SingleActiveLock(p)
            lock.acquire()
            lock.release()

        # 2. Subscribe sync + order status + RuntimeError -> 502 JSON + timestamped stop IDs.
        sync_calls = []

        class FailingSDK:
            def sync_subscriptions(self, added, evicted):
                sync_calls.append((list(added), list(evicted)))
                return {"subscribed": added, "unsubscribed": evicted}

            def place_limit_order(self, intent, trd_env="SIMULATE"):
                raise RuntimeError("OpenD TCP disconnected")

        bridge = FutuBridge(trd_env="SIMULATE", sdk=FailingSDK(), enabled=True)
        state = SidecarState(
            bridge=bridge,
            quota=QuotaPool(),
            throttler=SnapshotThrottler(),
            stop_watcher=SimulatedStopWatcher(),
            bearer_token="futu-pr3-tok",
        )
        srv = create_server("127.0.0.1", 0, state=state)
        port = srv.server_address[1]
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        try:
            def call(method, path, body=None):
                data = json.dumps(body).encode("utf-8") if body is not None else None
                req = request.Request(f"http://127.0.0.1:{port}{path}", data=data, method=method)
                req.add_header("Authorization", "Bearer futu-pr3-tok")
                if body is not None:
                    req.add_header("Content-Type", "application/json")
                with request.urlopen(req, timeout=5) as resp:
                    return resp.status, json.loads(resp.read().decode("utf-8"))

            code, sub_res = call("POST", "/subscribe", {"symbols": ["HK:00700.HK"], "pinned": True})
            self.assertEqual(code, 200)
            self.assertEqual(len(sync_calls), 1)
            self.assertEqual(sub_res["sync"]["subscribed"], ["HK:00700.HK"])

            with self.assertRaises(error.HTTPError) as ctx:
                call("POST", "/orders/limit", {"symbol": "HK:00700.HK", "side": "BUY", "qty": 100, "limit_price": 400})
            self.assertEqual(ctx.exception.code, 502)
            body_err = json.loads(ctx.exception.read().decode("utf-8"))
            self.assertIn("OpenD TCP disconnected", body_err["error"])
            ctx.exception.close()

            # Simulated order status route returns FILLED for known sim order
            sim_bridge = FutuBridge(trd_env="SIMULATE", enabled=False)
            oid = sim_bridge.submit_limit_order({"intent_id": "SIM-1", "symbol": "HK:00700.HK", "side": "BUY", "qty": 100, "limit_price": 399.0})
            st = sim_bridge.fetch_order_status(oid)
            self.assertEqual(st["status"], "FILLED")
            self.assertEqual(st["filled_qty"], 100.0)
        finally:
            srv.shutdown()
            srv.server_close()

    def test_parse_futu_time_ms_explicit_market_tz_and_pusher_attached(self) -> None:
        # HK 10:30:00 UTC+8 == 02:30:00 UTC
        expected_hk_ms = int(datetime(2026, 12, 18, 2, 30, 0, tzinfo=timezone.utc).timestamp() * 1000)
        self.assertEqual(parse_futu_time_ms("HK:00700.HK", "2026-12-18 10:30:00"), expected_hk_ms)
        # US winter 10:30:00 EST (UTC-5) == 15:30:00 UTC
        expected_us_ms = int(datetime(2026, 12, 18, 15, 30, 0, tzinfo=timezone.utc).timestamp() * 1000)
        self.assertEqual(parse_futu_time_ms("US:NVDA.US", "2026-12-18 10:30:00"), expected_us_ms)

        attached = []

        class FakeLiveSDK:
            def __init__(self, host, port):
                self.host = host
                self.port = port

            def attach_kline_pusher(self, hub_url, bearer_token):
                attached.append((hub_url, bearer_token))

            def check_health(self):
                return {"connected": True, "lv1_hk": True, "lv1_us": True, "captcha_required": False}

        env = {
            "FUTU_ENABLED": "true",
            "BROKER_FUTU_TOKEN": "tok-123",
            "INTEL_HUB_URL": "http://127.0.0.1:45547",
            "INTEL_HUB_API_TOKEN": "hub-tok-456",
        }
        with mock.patch.dict(os.environ, env, clear=False), mock.patch("app.LiveFutuSDK", FakeLiveSDK):
            srv = create_server("127.0.0.1", 0)
            srv.server_close()
        self.assertEqual(attached, [("http://127.0.0.1:45547", "hub-tok-456")])

    def test_quota_pool_thread_safety(self) -> None:
        import threading
        pool = QuotaPool(max_total=120, pinned_cap=20, dynamic_cap=80, cooldown_cap=20, cooldown_sec=0.01)
        errors: list[Exception] = []

        def worker(tid: int) -> None:
            try:
                for i in range(40):
                    sym = f"HK:{(tid * 100 + i) % 95:05d}.HK"
                    pool.subscribe([sym], pinned=False)
                    _ = pool.status()
                    _ = pool.is_subscribed(sym)
            except Exception as exc:  # pragma: no cover
                errors.append(exc)

        threads = [threading.Thread(target=worker, args=(t,)) for t in range(6)]
        for th in threads:
            th.start()
        for th in threads:
            th.join()
        self.assertEqual(errors, [])


if __name__ == "__main__":
    unittest.main()
