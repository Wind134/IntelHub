import math
import os
import random
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from crypto_fetch import align_macro_to_4h_causal
from markov_hmm import GaussianHMM3, StandardScaler
from markov_hmm_v2 import extract_asymmetric_4h_features
from markov_hmm_v4 import (
    OnlineExpertLearner,
    _run_v4_4h_segment,
    build_cross_asset_context,
)


def _make_4h_series(n: int = 600, seed: int = 19, trend_bias: float = 0.0):
    rng = random.Random(seed)
    t0 = 1790035200000
    px = 100.0
    bars = []
    for i in range(n):
        phase = (i // 150) % 2
        drift = trend_bias + (0.0025 if phase == 0 else -0.0028)
        ret = drift + rng.gauss(0.0, 0.011)
        o = px
        c = max(10.0, o * math.exp(ret))
        h = max(o, c) * (1.0 + abs(rng.gauss(0.004, 0.002)))
        l = min(o, c) * (1.0 - abs(rng.gauss(0.004, 0.002)))
        v = rng.uniform(500, 1500)
        tb = v * (0.58 if ret > 0 else 0.42)
        bars.append({
            "open_time_ms": t0 + i * 14400000,
            "close_time_ms": t0 + (i + 1) * 14400000 - 1,
            "open": o,
            "high": h,
            "low": l,
            "close": c,
            "volume": v,
            "taker_buy_base_vol": tb,
        })
        px = c
    return bars


class TestMarkovHMMV4(unittest.TestCase):
    def test_align_macro_to_4h_causal_enforces_24h_lag(self):
        day_ms = 24 * 3600 * 1000
        macro = [
            {"ts_ms": 100 * day_ms, "close": 500.0},
            {"ts_ms": 101 * day_ms, "close": 520.0},
        ]
        bars = [
            {"open_time_ms": 100 * day_ms + 4 * 3600 * 1000},   # before 100d + 24h -> None
            {"open_time_ms": 101 * day_ms},                      # == 100d + 24h -> sees day 100
            {"open_time_ms": 101 * day_ms + 20 * 3600 * 1000},  # still before 101d + 24h -> sees day 100
            {"open_time_ms": 102 * day_ms},                      # sees day 101
        ]
        out = align_macro_to_4h_causal(bars, macro, settle_lag_ms=day_ms)
        self.assertIsNone(out[0])
        self.assertEqual(out[1]["close"], 500.0)
        self.assertEqual(out[2]["close"], 500.0)
        self.assertEqual(out[3]["close"], 520.0)

    def test_short_staged_tp_and_fee_math(self):
        # Downtrend -> dead-cat bounce green bar -> red rejection -> drop hitting short TP1 & TP2.
        t0 = 1790035200000
        closes = [100.0] * 30 + [99, 98, 97, 96, 95, 94, 93, 92, 93.5, 95.5, 94.0] + [91, 88, 85, 82, 79, 76]
        bars = []
        for i, c in enumerate(closes):
            o = closes[i - 1] if i > 0 else c
            bars.append({
                "open_time_ms": t0 + i * 14400000,
                "close_time_ms": t0 + (i + 1) * 14400000 - 1,
                "open": o,
                "high": max(o, c) + 0.4,
                "low": min(o, c) - 0.4,
                "close": c,
                "volume": 1000.0,
                "taker_buy_base_vol": 350.0 if c <= o else 650.0,
            })
        feats = extract_asymmetric_4h_features(bars)
        train = [f for f in feats if f is not None]
        scaler = StandardScaler.fit(train)
        hmm = GaussianHMM3.fit(scaler.transform(train), max_iter=15)
        ctx = build_cross_asset_context("BTCUSDT", {"BTCUSDT": bars})

        seg = _run_v4_4h_segment(
            target_symbol="BTCUSDT",
            bars_4h=bars,
            features_4h=feats,
            context_4h=ctx,
            hmm=hmm,
            scaler=scaler,
            eval_start=30,
            eval_end=len(bars),
            mode="v4_twoway",
            fee_short_bps=12.0,
            tp1_atr=0.9,
            tp2_atr=2.0,
        )
        shorts = [t for t in seg["trades_log"] if t["side"] == "SHORT"]
        self.assertGreaterEqual(len(shorts), 1)
        self.assertGreater(shorts[0]["ret_pct"], 0.0)
        self.assertEqual(len(seg["trade_returns"]), len(seg["trades_log"]))

    def test_online_expert_learner_tilts_weights_and_cold_streak_brake(self):
        learner = OnlineExpertLearner()
        for _ in range(5):
            learner.update("short_rebound", 0.03)
            learner.update("long_pullback", -0.02)
        self.assertGreater(learner.weight_for("short_rebound"), learner.weight_for("long_pullback"))
        self.assertTrue(learner.is_expert_paused("long_pullback"))

        cold = OnlineExpertLearner()
        for _ in range(5):
            cold.update("hmm_rev_long", -0.015)
        self.assertAlmostEqual(cold.calibration_scale(), 0.55)

    def test_strict_no_lookahead_leakage_v4_selflearn(self):
        btc = _make_4h_series(560, seed=101)
        eth = _make_4h_series(560, seed=202)
        sol = _make_4h_series(560, seed=303)
        feats = extract_asymmetric_4h_features(eth)
        train = [f for f in feats[:260] if f is not None]
        scaler = StandardScaler.fit(train)
        hmm = GaussianHMM3.fit(scaler.transform(train), max_iter=15)

        cutoff = 430
        btc_m = [dict(b) for b in btc]
        eth_m = [dict(b) for b in eth]
        sol_m = [dict(b) for b in sol]
        for i in range(cutoff + 1, 560):
            for arr in (btc_m, eth_m, sol_m):
                arr[i]["open"] *= 0.1
                arr[i]["high"] *= 0.1
                arr[i]["low"] *= 0.1
                arr[i]["close"] *= 0.1

        ctx_orig = build_cross_asset_context("ETHUSDT", {"BTCUSDT": btc, "ETHUSDT": eth, "SOLUSDT": sol})
        ctx_mut = build_cross_asset_context("ETHUSDT", {"BTCUSDT": btc_m, "ETHUSDT": eth_m, "SOLUSDT": sol_m})
        feats_mut = extract_asymmetric_4h_features(eth_m)

        l1 = OnlineExpertLearner()
        l2 = OnlineExpertLearner()
        r1 = _run_v4_4h_segment("ETHUSDT", eth, feats, ctx_orig, hmm, scaler, 260, 560, mode="v4_twoway_cross_selflearn", learner=l1)
        r2 = _run_v4_4h_segment("ETHUSDT", eth_m, feats_mut, ctx_mut, hmm, scaler, 260, 560, mode="v4_twoway_cross_selflearn", learner=l2)

        t1 = [t for t in r1["trades_log"] if t["exit_idx"] <= cutoff]
        t2 = [t for t in r2["trades_log"] if t["exit_idx"] <= cutoff]
        self.assertEqual(t1, t2)

    def test_online_learner_shadow_auto_unpause(self):
        learner = OnlineExpertLearner(shadow_recovery=True)
        for _ in range(5):
            learner.update("long_pullback", -0.025)
        self.assertTrue(learner.is_expert_paused("long_pullback"))
        snap_p = learner.snapshot()["long_pullback"]
        self.assertEqual(snap_p["pause_count"], 1)
        self.assertEqual(snap_p["unpause_count"], 0)

        # Feed 3 winning shadow paper trades -> automatically unpauses!
        learner.update("long_pullback", 0.022, is_shadow=True)
        learner.update("long_pullback", 0.025, is_shadow=True)
        learner.update("long_pullback", 0.025, is_shadow=True)
        self.assertFalse(learner.is_expert_paused("long_pullback"))
        snap_u = learner.snapshot()["long_pullback"]
        self.assertEqual(snap_u["shadow_trades"], 3)
        self.assertEqual(snap_u["unpause_count"], 1)
        self.assertGreaterEqual(snap_u["ewma_wr_pct"], 48.0)

    def test_shadow_selflearn_strict_no_lookahead(self):
        btc = _make_4h_series(560, seed=11)
        feats = extract_asymmetric_4h_features(btc)
        train = [f for f in feats[:260] if f is not None]
        scaler = StandardScaler.fit(train)
        hmm = GaussianHMM3.fit(scaler.transform(train), max_iter=15)

        cutoff = 430
        btc_m = [dict(b) for b in btc]
        for i in range(cutoff + 1, 560):
            btc_m[i]["open"] *= 0.1
            btc_m[i]["high"] *= 0.1
            btc_m[i]["low"] *= 0.1
            btc_m[i]["close"] *= 0.1

        ctx_o = build_cross_asset_context("BTCUSDT", {"BTCUSDT": btc})
        ctx_m = build_cross_asset_context("BTCUSDT", {"BTCUSDT": btc_m})
        feats_m = extract_asymmetric_4h_features(btc_m)

        l1 = OnlineExpertLearner(shadow_recovery=True)
        l2 = OnlineExpertLearner(shadow_recovery=True)
        r1 = _run_v4_4h_segment("BTCUSDT", btc, feats, ctx_o, hmm, scaler, 260, 560, mode="v4_long_selflearn_shadow", learner=l1)
        r2 = _run_v4_4h_segment("BTCUSDT", btc_m, feats_m, ctx_m, hmm, scaler, 260, 560, mode="v4_long_selflearn_shadow", learner=l2)

        t1 = [t for t in r1["trades_log"] if t["exit_idx"] <= cutoff]
        t2 = [t for t in r2["trades_log"] if t["exit_idx"] <= cutoff]
        self.assertEqual(t1, t2)


if __name__ == "__main__":
    unittest.main()
