import math
import os
import sys
import unittest

HERE = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
if HERE not in sys.path:
    sys.path.insert(0, HERE)

from backtest import check_parameter_plateau, run_ema_crossover, run_walk_forward
from pit_adjust import pit_forward_adjust
from storage import CorpAction, DataGateError, ResearchStore, validate_data_gate


class QuantLabTests(unittest.TestCase):
    def test_unadjusted_storage_data_gate_and_pit_forward_adjust(self) -> None:
        store = ResearchStore(":memory:", prefer_duckdb=False)
        try:
            bars = [
                {
                    "symbol": "US:AAPL.US",
                    "timeframe": "1d",
                    "close_time_ms": 1000,
                    "open": 200.0,
                    "high": 205.0,
                    "low": 198.0,
                    "close": 202.0,
                    "volume": 1000.0,
                    "adjusted": False,
                },
                {
                    "symbol": "US:AAPL.US",
                    "timeframe": "1d",
                    "close_time_ms": 2000,
                    "open": 101.0,
                    "high": 104.0,
                    "low": 100.0,
                    "close": 103.0,
                    "volume": 2000.0,
                    "adjusted": False,
                },
            ]
            # Future 2-for-1 split at ex_time_ms=1500
            store.insert_raw_bars(bars)
            store.insert_corp_actions([CorpAction(symbol="US:AAPL.US", ex_time_ms=1500, split_ratio=2.0)])

            loaded_bars = store.load_bars("US:AAPL.US", "1d")
            actions = store.load_corp_actions("US:AAPL.US")

            # Data gate rejects missing corp_actions for equities
            with self.assertRaises(DataGateError):
                validate_data_gate(loaded_bars, corp_actions=None, require_corp_actions_for_equity=True)
            validate_data_gate(loaded_bars, corp_actions=actions)

            # Point-in-Time BEFORE split (as_of_ms=1200): ts=1000 price remains unsplit 202.0!
            pit_before = pit_forward_adjust(loaded_bars, actions, as_of_ms=1200)
            self.assertEqual(len(pit_before), 1)
            self.assertAlmostEqual(pit_before[0]["close"], 202.0)

            # Point-in-Time AFTER split (as_of_ms=2000): ts=1000 adjusted by 0.5 -> 101.0, volume*2 -> 2000
            pit_after = pit_forward_adjust(loaded_bars, actions, as_of_ms=2000)
            self.assertEqual(len(pit_after), 2)
            self.assertAlmostEqual(pit_after[0]["close"], 101.0)
            self.assertAlmostEqual(pit_after[0]["volume"], 2000.0)
            self.assertAlmostEqual(pit_after[1]["close"], 103.0)
        finally:
            store.close()

    def test_walk_forward_and_parameter_plateau_on_trending_series(self) -> None:
        # Build clean multi-cycle upward trend series so trend crossover maintains positive OOS plateau
        bars = []
        base_ts = 1700000000000
        px = 100.0
        for i in range(360):
            drift = 0.0025 + 0.012 * math.sin(i / 14.0)
            open_px = px
            close_px = px * (1.0 + drift)
            bars.append(
                {
                    "symbol": "US:SPY.US",
                    "timeframe": "1d",
                    "close_time_ms": base_ts + i * 86400000,
                    "open": open_px,
                    "high": max(open_px, close_px) * 1.004,
                    "low": min(open_px, close_px) * 0.996,
                    "close": close_px,
                    "volume": 10000.0,
                    "adjusted": False,
                }
            )
            px = close_px

        wf = run_walk_forward(bars, folds=3, fast_grid=[5, 8], slow_grid=[20, 26])
        self.assertEqual(wf.folds, 3)
        self.assertTrue(wf.passed, msg=f"walk-forward failed unexpectedly: {wf}")

        plat = check_parameter_plateau(bars, base_fast=8, base_slow=24)
        self.assertTrue(plat["plateau_passed"], msg=f"parameter plateau failed: {plat}")

    def test_ema_warmup_exclusion_and_next_bar_open_execution(self) -> None:
        # Build bars with a sharp uptrend strictly inside the first 25 bars, then flat afterwards.
        bars = []
        for i in range(40):
            px = 100.0 + i * 2.0 if i < 25 else 150.0
            bars.append({"open": px, "close": px})
        no_warmup = run_ema_crossover(bars, fast=3, slow=8, fee_bps=0.0, warmup_bars=0)
        with_warmup = run_ema_crossover(bars, fast=3, slow=8, fee_bps=0.0, warmup_bars=26)
        self.assertGreater(no_warmup["trades"], 0)
        self.assertEqual(with_warmup["trades"], 0.0)
        self.assertEqual(with_warmup["total_return_pct"], 0.0)


if __name__ == "__main__":
    unittest.main()
