from datetime import datetime, timezone
import os
import sys
import tempfile
import unittest

HERE = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
if HERE not in sys.path:
    sys.path.insert(0, HERE)

from collector import EdgeCollector, is_cn_trading_window, parse_symbols, run_loop
from providers import (
    CNDataRouter,
    RateLimitError,
    parse_cn_timestamp_ms,
    parse_tencent_mkline_rows,
    parse_tushare_rt_min_rows,
)
from spool import DiskRingSpool


class EdgeCollectorTests(unittest.TestCase):
    def test_failover_backoff_and_disk_spool_backfill(self) -> None:
        sleeps = []
        primary_calls = [0]

        def failing_primary(symbols):
            primary_calls[0] += 1
            raise RateLimitError("akshare 429")

        def baostock_fallback(symbols):
            return [
                {
                    "symbol": "CN:600519.SH",
                    "close_time_ms": 1776650700000 + i * 60000,
                    "open": 1500.0 + i,
                    "high": 1502.0 + i,
                    "low": 1499.0 + i,
                    "close": 1501.0 + i,
                    "volume": 500.0,
                    "adjusted": True,  # Router must coerce adjusted=False
                }
                for i in range(3)
            ]

        router = CNDataRouter(failing_primary, baostock_fallback, sleep_fn=sleeps.append)

        with tempfile.TemporaryDirectory() as tmp:
            spool = DiskRingSpool(os.path.join(tmp, "spool.db"), max_rows=100)
            try:
                online = [False]
                pushed = []

                def push(bars):
                    if not online[0]:
                        raise ConnectionError("VPS unreachable")
                    pushed.extend(bars)
                    return len(bars)

                ec = EdgeCollector(router, spool, push_fn=push, batch_size=2)

                # Pass 1: primary fails 3x with exponential backoff, fallback succeeds, push offline -> spooled on disk
                r1 = ec.collect_once(["CN:600519.SH"])
                self.assertEqual(primary_calls[0], 3)
                self.assertEqual(sleeps, [1.0, 2.0])
                self.assertEqual(r1["fetched"], 3)
                self.assertEqual(r1["flushed"], 0)
                self.assertEqual(r1["pending_spool"], 3)
                self.assertEqual(r1["push_failed"], 1)

                # Pass 2: VPS recovers -> drains spooled bars chronologically without duplicate loss
                router.primary_fn = lambda syms: []
                router.fallback_fn = None
                online[0] = True
                r2 = ec.collect_once(["CN:600519.SH"])
                self.assertEqual(r2["flushed"], 3)
                self.assertEqual(r2["pending_spool"], 0)
                self.assertEqual(len(pushed), 3)
                self.assertTrue(all(not b["adjusted"] for b in pushed))
                self.assertEqual(
                    [b["close_time_ms"] for b in pushed],
                    sorted(b["close_time_ms"] for b in pushed),
                )
            finally:
                spool.close()

    def test_parse_symbols_and_run_loop_cycles(self) -> None:
        expected_utc_ms = int(datetime(2026, 12, 18, 2, 30, 0, tzinfo=timezone.utc).timestamp() * 1000)
        self.assertEqual(parse_cn_timestamp_ms("2026-12-18 10:30:00"), expected_utc_ms)
        self.assertEqual(parse_cn_timestamp_ms("20261218103000", "%Y%m%d%H%M%S"), expected_utc_ms)

        self.assertEqual(
            parse_symbols(" cn:600519.sh, CN:300750.SZ ; cn:510300.sh "),
            ["CN:600519.SH", "CN:300750.SZ", "CN:510300.SH"],
        )
        with tempfile.TemporaryDirectory() as tmp:
            spool = DiskRingSpool(os.path.join(tmp, "loop_spool.db"), max_rows=50)
            try:
                router = CNDataRouter(lambda syms: [])
                ec = EdgeCollector(router, spool, push_fn=lambda bars: len(bars))
                logs = []
                sleeps = []
                cycles = run_loop(
                    ec,
                    ["CN:600519.SH"],
                    interval_sec=5.0,
                    max_cycles=2,
                    sleep_fn=sleeps.append,
                    log_fn=logs.append,
                )
                self.assertEqual(cycles, 2)
                self.assertEqual(len(logs), 2)
                self.assertEqual(sleeps, [5.0])
            finally:
                spool.close()

    def test_fetch_error_logged_and_tushare_parser(self) -> None:
        ts_payload = {
            "code": 0,
            "data": {
                "fields": ["ts_code", "freq", "time", "open", "close", "high", "low", "vol", "amount"],
                "items": [["600519.SH", "1MIN", "2026-12-18 15:00:00", 1516.44, 1516.44, 1516.44, 1516.44, 228283.0, 346177472]],
            },
        }
        bars = parse_tushare_rt_min_rows("CN:600519.SH", ts_payload)
        self.assertEqual(len(bars), 1)
        self.assertEqual(bars[0]["source"], "edge-tushare")
        self.assertFalse(bars[0]["adjusted"])
        expected_utc_ms = int(datetime(2026, 12, 18, 7, 0, 0, tzinfo=timezone.utc).timestamp() * 1000)
        self.assertEqual(bars[0]["close_time_ms"], expected_utc_ms)

        with tempfile.TemporaryDirectory() as tmp:
            spool = DiskRingSpool(os.path.join(tmp, "err_spool.db"), max_rows=50)
            try:
                logs = []

                def boom(syms):
                    raise RuntimeError("upstream down")

                router = CNDataRouter(boom, sleep_fn=lambda _: None)
                ec = EdgeCollector(router, spool, push_fn=lambda b: len(b), log_fn=logs.append)
                stats = ec.collect_once(["CN:600519.SH"])
                self.assertIn("upstream down", stats["fetch_error"])
                self.assertTrue(any("fetch failed" in msg for msg in logs))
            finally:
                spool.close()

    def test_tencent_parser_incremental_dedup_and_trading_window(self) -> None:
        raw_js = (
            'v_sh600519={"code":0,"data":{"sh600519":{"m1":['
            '["202612181459","1515.00","1516.00","1517.50","1514.50","123.00"],'
            '["202612181500","1516.00","1516.44","1516.80","1515.50","250.00"]'
            ']}}}'
        )
        bars = parse_tencent_mkline_rows("CN:600519.SH", raw_js)
        self.assertEqual(len(bars), 2)
        self.assertEqual(bars[0]["source"], "edge-tencent")
        self.assertFalse(bars[0]["adjusted"])
        # Tencent OCHL order: close=1516.0, high=1517.5, low=1514.5, volume lots*100=12300
        self.assertAlmostEqual(bars[0]["close"], 1516.0)
        self.assertAlmostEqual(bars[0]["high"], 1517.5)
        self.assertAlmostEqual(bars[0]["low"], 1514.5)
        self.assertAlmostEqual(bars[0]["volume"], 12300.0)
        expected_ms = int(datetime(2026, 12, 18, 7, 0, 0, tzinfo=timezone.utc).timestamp() * 1000)
        self.assertEqual(bars[1]["close_time_ms"], expected_ms)

        # Trading window: Fri 02:00 UTC = 10:00 BJT (open), Fri 04:00 UTC = 12:00 BJT (lunch), Sat (closed)
        self.assertTrue(is_cn_trading_window(datetime(2026, 12, 18, 2, 0, 0, tzinfo=timezone.utc)))
        self.assertFalse(is_cn_trading_window(datetime(2026, 12, 18, 4, 0, 0, tzinfo=timezone.utc)))
        self.assertFalse(is_cn_trading_window(datetime(2026, 12, 19, 2, 0, 0, tzinfo=timezone.utc)))

        # Incremental dedup: second identical fetch must only enqueue the latest forming bar (1 row), not all 2
        with tempfile.TemporaryDirectory() as tmp:
            spool = DiskRingSpool(os.path.join(tmp, "inc_spool.db"), max_rows=50)
            try:
                router = CNDataRouter(lambda syms: bars)
                pushed = []
                ec = EdgeCollector(router, spool, push_fn=lambda b: pushed.extend(b) or len(b))
                r1 = ec.collect_once(["CN:600519.SH"])
                r2 = ec.collect_once(["CN:600519.SH"])
                self.assertEqual(r1["fetched"], 2)
                self.assertEqual(r2["fetched"], 1)
                self.assertEqual(pushed[-1]["close_time_ms"], expected_ms)
            finally:
                spool.close()


if __name__ == "__main__":
    unittest.main()
