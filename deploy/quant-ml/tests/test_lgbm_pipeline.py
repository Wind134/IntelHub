"""Anti-leakage, purge-gap, export-fidelity, and accounting tests for deploy/quant-ml."""

from __future__ import annotations

import math
import sys
import unittest
from pathlib import Path

import lightgbm as lgb
import numpy as np
import pandas as pd

ML_DIR = Path(__file__).resolve().parents[1]
if str(ML_DIR) not in sys.path:
    sys.path.insert(0, str(ML_DIR))

from backtest import backtest_coin_oos
from features import FEATURE_COLS, build_crypto_4h_features
from model_pipeline import (
    export_booster_to_compact_json,
    predict_compact_json,
    train_predict_purged_walk_forward,
)


def _make_synthetic_bars(n: int, seed: int = 7, drift: float = 0.0005) -> list[dict]:
    rng = np.random.default_rng(seed)
    base_ms = 1_700_000_000_000
    step = 14_400_000
    px = 100.0
    out = []
    for i in range(n):
        r = drift + float(rng.normal(0, 0.015))
        o = px
        c = max(1.0, o * (1.0 + r))
        hi = max(o, c) * (1.0 + abs(float(rng.normal(0, 0.006))))
        lo = min(o, c) * (1.0 - abs(float(rng.normal(0, 0.006))))
        vol = 1000.0 + abs(float(rng.normal(0, 200.0)))
        tb = vol * float(np.clip(0.5 + 8.0 * r, 0.1, 0.9))
        out.append(
            {
                "open_time_ms": base_ms + i * step,
                "close_time_ms": base_ms + (i + 1) * step - 1,
                "open": o,
                "high": hi,
                "low": lo,
                "close": c,
                "volume": vol,
                "taker_buy_base_vol": tb,
            }
        )
        px = c
    return out


class TestLGBMPipeline(unittest.TestCase):
    def test_feature_causality_no_future_leak(self) -> None:
        bars_a = {
            "BTCUSDT": _make_synthetic_bars(200, seed=1),
            "ETHUSDT": _make_synthetic_bars(200, seed=2),
        }
        bars_b = {
            "BTCUSDT": [dict(b) for b in bars_a["BTCUSDT"]],
            "ETHUSDT": [dict(b) for b in bars_a["ETHUSDT"]],
        }
        # Violently perturb everything after index 120
        for sym in ("BTCUSDT", "ETHUSDT"):
            for i in range(121, 200):
                bars_b[sym][i]["open"] *= 3.0
                bars_b[sym][i]["high"] *= 4.0
                bars_b[sym][i]["low"] *= 0.2
                bars_b[sym][i]["close"] *= 3.5
                bars_b[sym][i]["volume"] *= 10.0

        fng = [
            {"ts_ms": bars_a["BTCUSDT"][i]["open_time_ms"], "value": float(20 + (i % 60))}
            for i in range(0, 200, 6)
        ]
        macro = {
            "SPY": [
                {"ts_ms": bars_a["BTCUSDT"][i]["open_time_ms"], "close": 400.0 + i * 0.5}
                for i in range(0, 200, 6)
            ]
        }

        df_a = build_crypto_4h_features(bars_a, fng, macro, warmup=60, horizon=18)
        df_b = build_crypto_4h_features(bars_b, fng, macro, warmup=60, horizon=18)

        sub_a = df_a[df_a["bar_idx"] <= 120].reset_index(drop=True)
        sub_b = df_b[df_b["bar_idx"] <= 120].reset_index(drop=True)
        for col in FEATURE_COLS:
            np.testing.assert_allclose(
                sub_a[col].to_numpy(dtype=np.float64),
                sub_b[col].to_numpy(dtype=np.float64),
                rtol=0.0,
                atol=0.0,
                equal_nan=True,
                err_msg=f"future leak detected in feature {col}",
            )

    def test_purged_walk_forward_enforces_purge_gap(self) -> None:
        bars = {
            "BTCUSDT": _make_synthetic_bars(420, seed=11),
            "ETHUSDT": _make_synthetic_bars(420, seed=12),
        }
        df = build_crypto_4h_features(bars, [], {}, warmup=60, horizon=18)
        wf = train_predict_purged_walk_forward(
            df,
            FEATURE_COLS,
            train_bars=180,
            test_bars=60,
            purge_bars=19,
            n_estimators=20,
        )
        self.assertGreaterEqual(wf["overall"]["folds"], 2)
        step_ms = 14_400_000
        for fold in wf["folds"]:
            gap_bars = (fold["test_start_ts"] - fold["train_cutoff_ts"]) / step_ms
            self.assertGreaterEqual(gap_bars, 20.0)

    def test_compact_json_export_matches_lightgbm_exact(self) -> None:
        rng = np.random.default_rng(99)
        X = rng.normal(size=(300, 6))
        X[rng.random(X.shape) < 0.08] = np.nan
        y = (X[:, 0] - 0.7 * X[:, 1] + np.nan_to_num(X[:, 2]) * 0.5 > 0).astype(np.float64)
        cols = [f"f{i}" for i in range(6)]
        dtrain = lgb.Dataset(X, label=y, feature_name=cols)
        booster = lgb.train(
            params={
                "objective": "binary",
                "num_leaves": 8,
                "max_depth": 3,
                "learning_rate": 0.08,
                "min_child_samples": 15,
                "verbose": -1,
            },
            train_set=dtrain,
            num_boost_round=25,
        )
        compact = export_booster_to_compact_json(booster, cols)
        expected = booster.predict(X)
        actual = np.array([predict_compact_json(compact, row.tolist()) for row in X], dtype=np.float64)
        max_diff = float(np.max(np.abs(expected - actual)))
        self.assertLess(max_diff, 1e-9)

    def test_backtest_fees_and_next_bar_open(self) -> None:
        # 6 bars: signal at close of bar 0 -> fill at bar 1 open (100.0) -> exit at bar 3 open/tp
        rows = []
        base_ms = 1_700_000_000_000
        prices = [
            (100, 101, 99, 100),   # bar 0: prob=0.80 triggers pending buy
            (100, 100.5, 99.5, 100),  # bar 1: fill at open=100
            (100, 100.5, 99.5, 100),  # bar 2: hold flat
            (100, 100.5, 99.5, 100),  # bar 3: max_hold_bars=3 exits at close=100
            (100, 100.5, 99.5, 100),
        ]
        for i, (o, h, l, c) in enumerate(prices):
            rows.append(
                {
                    "open_time_ms": base_ms + i * 14_400_000,
                    "open": float(o),
                    "high": float(h),
                    "low": float(l),
                    "close": float(c),
                    "atr14": 2.0,
                    "pred_prob": 0.80 if i == 0 else 0.20,
                    "fng_val": 40.0,
                    "fng_chg_5d": 0.0,
                }
            )
        m = backtest_coin_oos(
            pd.DataFrame(rows),
            mode="lgbm_pure",
            fee_per_side=0.001,
            slip_per_side=0.0,
            max_hold_bars=3,
        )
        self.assertEqual(m["trades"], 1)
        # Round-trip fee of 0.1% per side on flat price ~ -0.20%
        expected_ret = ((1.0 / 1.001) * (1.0 - 0.001) - 1.0) * 100.0
        self.assertAlmostEqual(m["total_return_pct"], round(expected_ret, 2), places=2)


if __name__ == "__main__":
    unittest.main()
