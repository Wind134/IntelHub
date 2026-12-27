"""Unit tests for stationary 12-coin Meta-Labeling pipeline."""

from __future__ import annotations

import sys
import unittest
from pathlib import Path

import numpy as np
import pandas as pd

ML_DIR = Path(__file__).resolve().parents[1]
if str(ML_DIR) not in sys.path:
    sys.path.insert(0, str(ML_DIR))

from meta_labeling import (
    STATIONARY_META_FEATURES,
    _replay_single_coin,
    run_meta_walk_forward,
)


class TestMetaLabeling(unittest.TestCase):
    def test_stationary_features_exclude_macro_levels(self) -> None:
        banned = {"vix_level", "spy_ret_5d", "dxy_ret_5d", "fng_val"}
        overlap = banned.intersection(STATIONARY_META_FEATURES)
        self.assertEqual(overlap, set())
        self.assertEqual(len(STATIONARY_META_FEATURES), 30)

    def test_meta_walk_forward_strict_exit_before_test_start(self) -> None:
        rng = np.random.default_rng(7)
        base_ms = 1_700_000_000_000
        rows = []
        for i in range(420):
            sig_ts = base_ms + i * 86_400_000
            exit_ts = sig_ts + 3 * 86_400_000
            rec = {
                "symbol": f"C{i % 3}",
                "signal_ts": sig_ts,
                "exit_ts": exit_ts,
                "base_size": 0.8,
                "net_ret": 0.02 if (i % 2 == 0) else -0.015,
                "meta_y": 1.0 if (i % 2 == 0) else 0.0,
            }
            for f in STATIONARY_META_FEATURES:
                rec[f] = float(rng.normal(0.0, 1.0))
            rows.append(rec)
        df = pd.DataFrame(rows)
        wf = run_meta_walk_forward(df, STATIONARY_META_FEATURES, step_days=60, min_train_trades=100)
        self.assertGreaterEqual(len(wf["folds"]), 2)
        for fold in wf["folds"]:
            self.assertLess(fold["max_train_exit_ts"], fold["min_test_signal_ts"])

    def test_meta_replay_filtering_math(self) -> None:
        df = pd.DataFrame(
            [
                {"signal_ts": 1, "base_size": 0.5, "net_ret": 0.10, "p_lgbm": 0.65, "p_logreg": 0.60},
                {"signal_ts": 2, "base_size": 1.0, "net_ret": -0.05, "p_lgbm": 0.40, "p_logreg": 0.40},
            ]
        )
        base = _replay_single_coin(df, "v5_baseline")
        self.assertEqual(base["trades"], 2)
        self.assertAlmostEqual(base["ret_pct"], round((1.05 * 0.95 - 1.0) * 100.0, 2), places=2)

        filt = _replay_single_coin(df, "v5_meta_lgbm_filter50")
        self.assertEqual(filt["trades"], 1)
        self.assertAlmostEqual(filt["ret_pct"], 5.0, places=2)
        self.assertEqual(filt["wr_pct"], 100.0)


if __name__ == "__main__":
    unittest.main()
