import math
import os
import random
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from markov_hmm import GaussianHMM3, StandardScaler
from markov_hmm_v2 import extract_asymmetric_4h_features
from markov_hmm_v3 import (
    _rsi,
    _run_v3_4h_segment,
    run_v3_4h_walk_forward,
)


def _make_4h_bars(n: int = 720, seed: int = 33):
    rng = random.Random(seed)
    t0 = 1790035200000
    px = 100.0
    bars = []
    for i in range(n):
        # Gentle mean-reverting oscillation around a slow wave
        wave = 0.004 * math.sin(i / 8.0)
        ret = wave + rng.gauss(0.0, 0.012)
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


class TestMarkovHMMV3(unittest.TestCase):
    def test_causal_rsi_extremes_and_no_future_leak(self):
        up = [100.0 + i * 2.0 for i in range(30)]
        down = [100.0 - i * 2.0 for i in range(30)]
        self.assertGreater(_rsi(up)[-1], 95.0)
        self.assertLess(_rsi(down)[-1], 5.0)

        mutated = list(up)
        mutated[25] = 1.0
        self.assertEqual(_rsi(up)[:25], _rsi(mutated)[:25])

    def test_partial_tp_combines_into_single_round_trip_trade(self):
        # Construct deterministic drop -> oversold green bounce -> rally (TP1) -> further rally (TP2)
        t0 = 1790035200000
        closes = [100.0] * 25 + [98, 95, 92, 89, 86, 84, 83, 82, 83.5] + [86, 89, 93, 97, 102, 106, 108]
        bars = []
        for i, c in enumerate(closes):
            o = closes[i - 1] if i > 0 else c
            bars.append({
                "open_time_ms": t0 + i * 14400000,
                "close_time_ms": t0 + (i + 1) * 14400000 - 1,
                "open": o,
                "high": max(o, c) + 0.3,
                "low": min(o, c) - 0.3,
                "close": c,
                "volume": 1000.0,
                "taker_buy_base_vol": 650.0 if c > o else 350.0,
            })
        feats = extract_asymmetric_4h_features(bars)
        seg = _run_v3_4h_segment(
            bars_4h=bars,
            features_4h=feats,
            hmm=None,
            scaler=None,
            eval_start=25,
            eval_end=len(bars),
            mode="v3_base_rev",
            fee_bps=10.0,
            rsi_entry=45.0,
            tp1_atr=0.8,
            tp2_atr=2.0,
            stop_atr=2.5,
        )
        self.assertEqual(len(seg["trade_returns"]), 1)
        self.assertTrue(seg["trades_log"][0]["stage1_hit"])
        self.assertGreater(seg["trade_returns"][0], 0.0)
        self.assertAlmostEqual(seg["equity_end"], 1.0 + seg["trade_returns"][0], places=6)

    def test_strict_no_lookahead_leakage_v3(self):
        bars = _make_4h_bars(600, seed=41)
        feats = extract_asymmetric_4h_features(bars)
        train = [f for f in feats[:300] if f is not None]
        scaler = StandardScaler.fit(train)
        hmm = GaussianHMM3.fit(scaler.transform(train), max_iter=20)

        cutoff = 460
        mutated = [dict(b) for b in bars]
        for i in range(cutoff + 1, len(mutated)):
            mutated[i]["open"] *= 0.1
            mutated[i]["high"] *= 0.1
            mutated[i]["low"] *= 0.1
            mutated[i]["close"] *= 0.1
        m_feats = extract_asymmetric_4h_features(mutated)

        for mode in ("v3_hmm_rev", "v3_hmm_dip"):
            r_orig = _run_v3_4h_segment(bars, feats, hmm, scaler, 300, len(bars), mode=mode)
            r_mut = _run_v3_4h_segment(mutated, m_feats, hmm, scaler, 300, len(mutated), mode=mode)
            t_orig = [t for t in r_orig["trades_log"] if t["exit_idx"] <= cutoff]
            t_mut = [t for t in r_mut["trades_log"] if t["exit_idx"] <= cutoff]
            self.assertEqual(t_orig, t_mut)

    def test_walk_forward_auto_tuned_runs_cleanly(self):
        bars = _make_4h_bars(720, seed=71)
        wf = run_v3_4h_walk_forward(bars, mode="v3_hmm_wf_opt", train_bars_4h=300, test_bars_4h=180)
        self.assertGreaterEqual(wf.folds, 2)
        self.assertGreaterEqual(wf.win_rate_pct, 0.0)
        self.assertLessEqual(wf.win_rate_pct, 100.0)


if __name__ == "__main__":
    unittest.main()
