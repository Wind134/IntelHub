"""Unit tests for cross-asset ETF rotation and A-share V2 buffered + PIT fundamentals pipeline."""

from __future__ import annotations

import sys
import unittest
from pathlib import Path

import numpy as np
import pandas as pd

ML_DIR = Path(__file__).resolve().parents[1]
if str(ML_DIR) not in sys.path:
    sys.path.insert(0, str(ML_DIR))

from cn_v2_monthly import backtest_cn_buffered_portfolio, merge_fina_pit
from etf_rotation import run_etf_strategy


def _make_etf_df(n_days: int = 160) -> pd.DataFrame:
    dates = [f"2025{(i // 22) + 1:02d}{(i % 22) + 1:02d}" for i in range(n_days)]
    rows = []
    specs = [
        ("510300.SH", 0.0020),   # strong uptrend
        ("518880.SH", 0.0012),   # moderate uptrend
        ("513100.SH", -0.0015),  # downtrend
        ("511260.SH", 0.0002),   # steady bond fallback
    ]
    for code, drift in specs:
        px = 10.0
        for d in dates:
            px = px * (1.0 + drift)
            rows.append(
                {
                    "ts_code": code,
                    "name": code,
                    "trade_date": d,
                    "open": px,
                    "high": px * 1.005,
                    "low": px * 0.995,
                    "close": px,
                    "vol": 100000.0,
                    "amount": 1000000.0,
                    "adj_factor": 1.0,
                }
            )
    return pd.DataFrame(rows)


class TestETFAndCNV2(unittest.TestCase):
    def test_etf_dual_momentum_selects_uptrends_and_deducts_cost(self) -> None:
        df = _make_etf_df(160)
        res = run_etf_strategy(df, strategy="etf_dual_mom_top2", cost_per_side=0.0003)
        self.assertGreater(res["full"]["total_ret_pct"], 10.0)
        latest = " ".join(res["latest_weights"].keys())
        self.assertIn("510300.SH", latest)
        self.assertIn("518880.SH", latest)
        self.assertNotIn("513100.SH", latest)

    def test_fina_indicator_ann_date_strict_no_lookahead(self) -> None:
        feat = pd.DataFrame(
            [
                {"trade_date": "20260429", "ts_code": "600001.SH", "ep_ttm": 0.1},
                {"trade_date": "20260430", "ts_code": "600001.SH", "ep_ttm": 0.1},
                {"trade_date": "20260501", "ts_code": "600001.SH", "ep_ttm": 0.1},
                {"trade_date": "20260429", "ts_code": "600002.SH", "ep_ttm": 0.1},
                {"trade_date": "20260430", "ts_code": "600002.SH", "ep_ttm": 0.1},
                {"trade_date": "20260501", "ts_code": "600002.SH", "ep_ttm": 0.1},
            ]
        )
        # Report period end_date is 20260331, but announced on 20260430!
        # Strict allow_exact_matches=False means 20260430 MUST NOT see it yet; only 20260501 sees it.
        fina = pd.DataFrame(
            [
                {"ts_code": "600001.SH", "ann_date": "20260101", "end_date": "20251231", "roe": 5.0, "roe_dt": 5.0, "netprofit_yoy": 1.0, "or_yoy": 1.0, "grossprofit_margin": 20.0, "debt_to_assets": 40.0},
                {"ts_code": "600001.SH", "ann_date": "20260430", "end_date": "20260331", "roe": 30.0, "roe_dt": 30.0, "netprofit_yoy": 50.0, "or_yoy": 40.0, "grossprofit_margin": 60.0, "debt_to_assets": 20.0},
                {"ts_code": "600002.SH", "ann_date": "20260101", "end_date": "20251231", "roe": 15.0, "roe_dt": 15.0, "netprofit_yoy": 10.0, "or_yoy": 10.0, "grossprofit_margin": 30.0, "debt_to_assets": 50.0},
            ]
        )
        merged = merge_fina_pit(feat, fina)
        # On 20260430 (same day as announcement), 600001 still has ROE=5 < 600002 ROE=15 -> lower rank
        r_0430 = merged[(merged["trade_date"] == "20260430") & (merged["ts_code"] == "600001.SH")]["roe_dt"].iloc[0]
        # On 20260501 (day after announcement), 600001 has ROE=30 > 600002 ROE=15 -> higher rank
        r_0501 = merged[(merged["trade_date"] == "20260501") & (merged["ts_code"] == "600001.SH")]["roe_dt"].iloc[0]
        self.assertLess(r_0430, r_0501)

    def test_cn_buffer_band_reduces_turnover(self) -> None:
        # 2 rebalance dates (0 and 20): on date 20, A drops from rank 1 to rank 2 (inside buffer=3)
        dates = [f"202601{(i % 20) + 1:02d}" if i < 20 else f"202602{(i % 20) + 1:02d}" for i in range(40)]
        rows = []
        for i, d in enumerate(dates):
            for code, sc0, sc1 in (("A", 0.9, 0.5), ("B", 0.8, 0.95), ("C", 0.7, 0.85)):
                rows.append(
                    {
                        "trade_date": d,
                        "ts_code": code,
                        "pred_lgbm": sc0 if i < 20 else sc1,
                        "can_buy_next": True,
                        "can_sell_open": True,
                        "fwd_ret": 0.01,
                    }
                )
        df = pd.DataFrame(rows)
        nobuf = backtest_cn_buffered_portfolio(df, "pred_lgbm", top_k=1, buffer_k=1, rebal_step=20)
        buf = backtest_cn_buffered_portfolio(df, "pred_lgbm", top_k=1, buffer_k=3, rebal_step=20)
        self.assertLess(buf["avg_turnover_pct"], nobuf["avg_turnover_pct"])


if __name__ == "__main__":
    unittest.main()
