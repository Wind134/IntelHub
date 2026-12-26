import math
import os
import random
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from markov_hmm import (
    GaussianHMM3,
    STATE_HIGH_RISK,
    STATE_TREND_UP,
    StandardScaler,
)
from markov_hmm_v2 import (
    extract_asymmetric_4h_features,
    fit_v2_4h_folds,
    resample_30m_to_4h_causal,
    run_v2_4h_walk_forward,
    run_v2_mtf_walk_forward,
)


def _make_30m_series(n: int = 800, seed: int = 21):
    rng = random.Random(seed)
    t0 = 1790035200000  # aligned cleanly to 4H boundary (UTC 00:00)
    px = 50000.0
    bars = []
    for i in range(n):
        phase = (i // 160) % 3
        if phase == 0:
            ret = rng.gauss(0.0018, 0.003)
            buy_ratio = rng.uniform(0.55, 0.68)
        elif phase == 1:
            ret = rng.gauss(0.0, 0.0025)
            buy_ratio = rng.uniform(0.45, 0.55)
        else:
            ret = rng.gauss(-0.0022, 0.009)
            buy_ratio = rng.uniform(0.30, 0.45)
        o = px
        c = max(100.0, o * math.exp(ret))
        h = max(o, c) * (1.0 + abs(rng.gauss(0.002, 0.001)))
        l = min(o, c) * (1.0 - abs(rng.gauss(0.002, 0.001)))
        v = rng.uniform(100, 300)
        bars.append({
            "open_time_ms": t0 + i * 1800000,
            "close_time_ms": t0 + (i + 1) * 1800000 - 1,
            "open": o,
            "high": h,
            "low": l,
            "close": c,
            "volume": v,
            "taker_buy_base_vol": v * buy_ratio,
        })
        px = c
    return bars


class TestMarkovHMMV2(unittest.TestCase):
    def test_resample_30m_to_4h_causal_visibility_and_ohlcv(self):
        bars = _make_30m_series(24, seed=1)
        bars_4h, idx_map = resample_30m_to_4h_causal(bars)
        self.assertEqual(len(bars_4h), 3)
        # First 7 bars (0..6) must NOT see the 4H bar yet.
        for i in range(7):
            self.assertEqual(idx_map[i], -1)
        # At bar 7 (8th 30m slot), 4H bar 0 closes and becomes visible.
        self.assertEqual(idx_map[7], 0)
        self.assertEqual(idx_map[14], 0)
        self.assertEqual(idx_map[15], 1)
        self.assertEqual(idx_map[23], 2)

        b0 = bars_4h[0]
        self.assertAlmostEqual(b0["open"], bars[0]["open"])
        self.assertAlmostEqual(b0["close"], bars[7]["close"])
        self.assertAlmostEqual(b0["high"], max(b["high"] for b in bars[:8]))
        self.assertAlmostEqual(b0["low"], min(b["low"] for b in bars[:8]))
        self.assertAlmostEqual(b0["volume"], sum(b["volume"] for b in bars[:8]))
        self.assertAlmostEqual(b0["taker_buy_base_vol"], sum(b["taker_buy_base_vol"] for b in bars[:8]))

    def test_asymmetric_downside_risk_separates_bull_breakout_from_crash(self):
        # Construct 60 4H bars: 20 green breakouts (+4% each), 20 flat chop, 20 sharp red dumps (-4% each)
        t0 = 1790035200000
        px = 100.0
        bars_4h = []
        for i in range(60):
            seg = (i // 20) % 3
            if seg == 0:
                o = px
                c = px * 1.04
                h = c * 1.005
                l = o
                tb_ratio = 0.72
            elif seg == 1:
                o = px
                c = px * (1.002 if i % 2 == 0 else 0.998)
                h = max(o, c) * 1.003
                l = min(o, c) * 0.997
                tb_ratio = 0.50
            else:
                o = px
                c = px * 0.955
                h = o * 1.002
                l = c * 0.992
                tb_ratio = 0.28
            v = 1000.0
            bars_4h.append({
                "open_time_ms": t0 + i * 14400000,
                "close_time_ms": t0 + (i + 1) * 14400000 - 1,
                "open": o,
                "high": h,
                "low": l,
                "close": c,
                "volume": v,
                "taker_buy_base_vol": v * tb_ratio,
            })
            px = c

        feats = extract_asymmetric_4h_features(bars_4h)
        bull_feat = feats[18]
        crash_feat = feats[58]
        self.assertIsNotNone(bull_feat)
        self.assertIsNotNone(crash_feat)
        # Green breakout has near-zero downside risk despite huge upward return!
        self.assertLess(bull_feat[1], 0.002)
        self.assertGreater(crash_feat[1], 0.025)

        train = [f for f in feats if f is not None]
        scaler = StandardScaler.fit(train)
        hmm = GaussianHMM3.fit(scaler.transform(train), max_iter=30)
        p_bull, _ = hmm.filter_step(None, scaler.transform_one(bull_feat), temp=2.0)
        p_crash, _ = hmm.filter_step(None, scaler.transform_one(crash_feat), temp=2.0)
        self.assertGreater(p_bull[STATE_TREND_UP], p_bull[STATE_HIGH_RISK])
        self.assertGreater(p_crash[STATE_HIGH_RISK], p_crash[STATE_TREND_UP])

    def test_temperature_softening_increases_entropy(self):
        rng = random.Random(3)
        rows = []
        for k in range(3):
            for _ in range(40):
                rows.append([rng.gauss(k * 2.0 - 2.0, 0.4), rng.gauss(k * 1.5, 0.4), rng.gauss(0.0, 0.5)])
        hmm = GaussianHMM3.fit(rows, max_iter=20)
        obs = [1.2, 0.9, 0.1]
        p_sharp, _ = hmm.filter_step(None, obs, temp=1.0)
        p_soft, _ = hmm.filter_step(None, obs, temp=3.0)
        p_default, _ = hmm.filter_step(None, obs)
        self.assertEqual(p_sharp, p_default)
        # Entropy of softened posterior must be strictly higher (less overconfident).
        h_sharp = -sum(p * math.log(max(p, 1e-12)) for p in p_sharp)
        h_soft = -sum(p * math.log(max(p, 1e-12)) for p in p_soft)
        self.assertGreater(h_soft, h_sharp)

    def test_strict_no_lookahead_leakage_v2_mtf(self):
        bars = _make_30m_series(960, seed=55)
        cutoff = 640
        mutated = [dict(b) for b in bars]
        for i in range(cutoff + 1, len(mutated)):
            mutated[i]["open"] *= 0.1
            mutated[i]["high"] *= 0.1
            mutated[i]["low"] *= 0.1
            mutated[i]["close"] *= 0.1
            mutated[i]["volume"] *= 15.0

        b4_orig, map_orig = resample_30m_to_4h_causal(bars)
        b4_mut, map_mut = resample_30m_to_4h_causal(mutated)
        self.assertEqual(map_orig[: cutoff + 1], map_mut[: cutoff + 1])
        last_vis = map_orig[cutoff]
        self.assertEqual(b4_orig[: last_vis + 1], b4_mut[: last_vis + 1])

        f4_orig = extract_asymmetric_4h_features(b4_orig)
        f4_mut = extract_asymmetric_4h_features(b4_mut)
        self.assertEqual(f4_orig[: last_vis + 1], f4_mut[: last_vis + 1])

        r_orig = run_v2_mtf_walk_forward(bars, mode="v2_hmm_mtf", train_bars_30m=480, test_bars_30m=240, em_max_iter=15)
        r_mut = run_v2_mtf_walk_forward(mutated, mode="v2_hmm_mtf", train_bars_30m=480, test_bars_30m=240, em_max_iter=15)
        self.assertEqual(r_orig.fold_details[0]["return_pct"], r_mut.fold_details[0]["return_pct"])

    def test_v2_4h_prefit_equivalence(self):
        bars_30m = _make_30m_series(4000, seed=77)
        bars_4h, _ = resample_30m_to_4h_causal(bars_30m)
        prefit = fit_v2_4h_folds(bars_4h, train_bars_4h=200, test_bars_4h=100, em_max_iter=15)
        wf_inline = run_v2_4h_walk_forward(bars_4h, mode="v2_hmm_4h", train_bars_4h=200, test_bars_4h=100, em_max_iter=15)
        wf_prefit = run_v2_4h_walk_forward(
            bars_4h, mode="v2_hmm_4h", train_bars_4h=200, test_bars_4h=100, em_max_iter=15, prefit_folds=prefit
        )
        self.assertEqual(wf_inline.total_return_pct, wf_prefit.total_return_pct)
        self.assertEqual(wf_inline.fold_returns_pct, wf_prefit.fold_returns_pct)
        self.assertEqual(wf_inline.trades, wf_prefit.trades)


if __name__ == "__main__":
    unittest.main()
