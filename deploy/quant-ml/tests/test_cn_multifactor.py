"""Unit tests for A-share cross-sectional LightGBM multi-factor pipeline."""

from __future__ import annotations

import sys
import unittest
from pathlib import Path

import lightgbm as lgb
import numpy as np
import pandas as pd

ML_DIR = Path(__file__).resolve().parents[1]
if str(ML_DIR) not in sys.path:
    sys.path.insert(0, str(ML_DIR))

from cn_features import CN_FEATURE_COLS, build_cn_cross_sectional_features
from cn_lgbm_pipeline import (
    backtest_cn_weekly_portfolio,
    predict_regression_compact_json,
    train_predict_cn_walk_forward,
)
from model_pipeline import export_booster_to_compact_json


def _make_cn_panel(n_days: int = 120, n_stocks: int = 20, seed: int = 17) -> tuple[pd.DataFrame, pd.DataFrame]:
    rng = np.random.default_rng(seed)
    dates = [f"2025{(i // 22) + 1:02d}{(i % 22) + 1:02d}" for i in range(n_days)]
    codes = [f"60{i:04d}.SH" for i in range(n_stocks)]
    rows = []
    for c in codes:
        px = 10.0 + float(rng.uniform(0, 20))
        for d in dates:
            r = float(rng.normal(0.0005, 0.02))
            o = px
            cl = max(1.0, o * (1.0 + r))
            hi = max(o, cl) * 1.01
            lo = min(o, cl) * 0.99
            vol = 10000.0 + abs(float(rng.normal(0, 2000)))
            amt = vol * cl / 10.0
            rows.append(
                {
                    "trade_date": d,
                    "ts_code": c,
                    "open": o,
                    "high": hi,
                    "low": lo,
                    "close": cl,
                    "pre_close": px,
                    "pct_chg": r * 100.0,
                    "vol": vol,
                    "amount": amt,
                    "adj_factor": 1.0,
                    "turnover_rate_f": 2.5 + float(rng.uniform(0, 3)),
                    "volume_ratio": 1.0 + float(rng.uniform(0, 1)),
                    "pe_ttm": 15.0 + float(rng.uniform(0, 20)),
                    "pb": 2.0 + float(rng.uniform(0, 2)),
                    "ps_ttm": 3.0 + float(rng.uniform(0, 3)),
                    "circ_mv": 500000.0 + float(rng.uniform(0, 500000)),
                    "net_mf_amount": float(rng.normal(0, amt * 0.01)),
                    "elg_lg_net": float(rng.normal(0, amt * 0.008)),
                }
            )
            px = cl
    basic = pd.DataFrame([{"ts_code": c, "name": f"股票{i}", "list_date": "20180101"} for i, c in enumerate(codes)])
    return pd.DataFrame(rows), basic


class TestCNMultifactor(unittest.TestCase):
    def test_cn_features_strict_causality(self) -> None:
        panel_a, basic = _make_cn_panel(n_days=110, n_stocks=15, seed=3)
        panel_b = panel_a.copy()
        cutoff = sorted(panel_a["trade_date"].unique())[85]
        mask = panel_b["trade_date"] > cutoff
        panel_b.loc[mask, "open"] *= 3.0
        panel_b.loc[mask, "close"] *= 3.0
        panel_b.loc[mask, "amount"] *= 5.0

        fa = build_cn_cross_sectional_features(panel_a, basic, top_n_liquid=15, min_list_days=20, horizon_days=5)
        fb = build_cn_cross_sectional_features(panel_b, basic, top_n_liquid=15, min_list_days=20, horizon_days=5)

        sa = fa[fa["trade_date"] <= cutoff].reset_index(drop=True)
        sb = fb[fb["trade_date"] <= cutoff].reset_index(drop=True)
        for col in CN_FEATURE_COLS:
            np.testing.assert_allclose(
                sa[col].to_numpy(dtype=np.float64),
                sb[col].to_numpy(dtype=np.float64),
                rtol=0.0,
                atol=0.0,
                equal_nan=True,
                err_msg=f"future leak in {col}",
            )

    def test_cn_walk_forward_enforces_7day_purge_gap(self) -> None:
        panel, basic = _make_cn_panel(n_days=140, n_stocks=25, seed=5)
        feat = build_cn_cross_sectional_features(panel, basic, top_n_liquid=25, min_list_days=20, horizon_days=5)
        wf = train_predict_cn_walk_forward(
            feat,
            CN_FEATURE_COLS,
            initial_train_days=60,
            step_days=20,
            purge_days=7,
            n_estimators=20,
        )
        self.assertGreaterEqual(len(wf["folds"]), 2)
        for fold in wf["folds"]:
            self.assertLessEqual(fold["train_cutoff_idx"] + 7, fold["test_start_idx"])

    def test_cn_portfolio_respects_limit_up_and_costs(self) -> None:
        # Stock A has highest score but is limit-up unbuyable; B and C are buyable.
        df = pd.DataFrame(
            [
                {"trade_date": "20260105", "ts_code": "600001.SH", "pred_lgbm": 0.99, "can_buy_next": False, "can_sell_open": True, "fwd_ret": 0.50},
                {"trade_date": "20260105", "ts_code": "600002.SH", "pred_lgbm": 0.80, "can_buy_next": True, "can_sell_open": True, "fwd_ret": 0.10},
                {"trade_date": "20260105", "ts_code": "600003.SH", "pred_lgbm": 0.70, "can_buy_next": True, "can_sell_open": True, "fwd_ret": 0.00},
            ]
        )
        res = backtest_cn_weekly_portfolio(df, "pred_lgbm", top_k=2, buy_cost=0.0013, sell_cost=0.0018)
        # Should pick B (+10%) and C (0%) => +5.0% gross minus 0.13% buy cost = +4.87%
        self.assertAlmostEqual(res["stats"]["total_ret_pct"], 4.87, places=2)

    def test_cn_regression_json_export_exact(self) -> None:
        rng = np.random.default_rng(13)
        X = rng.normal(size=(300, 6)).astype(np.float32)
        y = (0.3 * X[:, 0] - 0.2 * X[:, 1] + 0.1 * rng.normal(size=300)).astype(np.float32)
        cols = [f"c{i}" for i in range(6)]
        booster = lgb.train(
            params={"objective": "regression", "num_leaves": 8, "max_depth": 3, "learning_rate": 0.08, "verbose": -1},
            train_set=lgb.Dataset(X, label=y, feature_name=cols),
            num_boost_round=20,
        )
        compact = export_booster_to_compact_json(booster, cols)
        expected = booster.predict(X)
        actual = np.array([predict_regression_compact_json(compact, r.tolist()) for r in X], dtype=np.float64)
        self.assertLess(float(np.max(np.abs(expected - actual))), 1e-9)


if __name__ == "__main__":
    unittest.main()
