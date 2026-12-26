import math
import os
import random
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from crypto_fetch import attach_funding_rates_causal
from markov_hmm import (
    GaussianHMM3,
    STATE_CHOP_RANGE,
    STATE_HIGH_RISK,
    STATE_TREND_UP,
    StandardScaler,
    extract_crypto_30m_features,
    fit_walk_forward_models,
    format_plain_status,
    run_baseline_30m,
    run_hmm_regime_momentum,
    run_walk_forward_hmm,
)


def _make_synthetic_bars(n: int = 1600, seed: int = 42):
    rng = random.Random(seed)
    px = 50000.0
    t_ms = 1790000000000
    bars = []
    # Alternate persistent regimes: 0=trend up, 1=chop, 2=high-vol crash
    regime = 0
    for i in range(n):
        if i % 160 == 0:
            regime = (i // 160) % 3
        if regime == 0:
            ret = rng.gauss(0.0022, 0.0035)
            spread = abs(rng.gauss(0.003, 0.001))
            buy_ratio = rng.uniform(0.54, 0.68)
            vol = rng.uniform(120, 220)
        elif regime == 1:
            ret = rng.gauss(0.0, 0.0028)
            spread = abs(rng.gauss(0.003, 0.001))
            buy_ratio = rng.uniform(0.45, 0.55)
            vol = rng.uniform(80, 140)
        else:
            ret = rng.gauss(-0.0030, 0.0150)
            spread = abs(rng.gauss(0.018, 0.005))
            buy_ratio = rng.uniform(0.28, 0.45)
            vol = rng.uniform(280, 500)

        open_px = px
        close_px = max(100.0, open_px * math.exp(ret))
        high_px = max(open_px, close_px) * (1.0 + spread * 0.5)
        low_px = min(open_px, close_px) * (1.0 - spread * 0.5)
        bars.append({
            "open_time_ms": t_ms + i * 1800000,
            "close_time_ms": t_ms + (i + 1) * 1800000 - 1,
            "open": open_px,
            "high": high_px,
            "low": low_px,
            "close": close_px,
            "volume": vol,
            "taker_buy_base_vol": vol * buy_ratio,
            "funding_rate": 0.0001 if regime == 0 else (-0.0003 if regime == 2 else 0.0),
        })
        px = close_px
    return bars


class TestMarkovHMM(unittest.TestCase):
    def test_synthetic_regime_recovery_and_canonical_order(self):
        rng = random.Random(7)
        # 3 distinct Gaussian clusters: trend-up, chop, high-risk
        seq = []
        for seg_idx in range(18):
            st = seg_idx % 3
            for _ in range(35):
                if st == 0:
                    seq.append([rng.gauss(0.003, 0.001), rng.gauss(0.004, 0.001), rng.gauss(0.25, 0.05)])
                elif st == 1:
                    seq.append([rng.gauss(0.0, 0.001), rng.gauss(0.003, 0.001), rng.gauss(0.0, 0.05)])
                else:
                    seq.append([rng.gauss(-0.004, 0.004), rng.gauss(0.022, 0.004), rng.gauss(-0.30, 0.08)])

        scaler = StandardScaler.fit(seq)
        hmm = GaussianHMM3.fit(scaler.transform(seq), max_iter=30)

        # Canonical ordering: HIGH_RISK has highest vol mean; TREND_UP > CHOP_RANGE in return/flow.
        self.assertGreater(hmm.means[STATE_HIGH_RISK][1], hmm.means[STATE_TREND_UP][1])
        self.assertGreater(hmm.means[STATE_HIGH_RISK][1], hmm.means[STATE_CHOP_RANGE][1])
        self.assertGreater(hmm.means[STATE_TREND_UP][0], hmm.means[STATE_CHOP_RANGE][0])
        # Diagonal persistence should be high for contiguous blocks.
        for k in range(3):
            self.assertGreater(hmm.trans[k][k], 0.75)

        post, pred = hmm.filter_step(None, scaler.transform_one([0.0035, 0.004, 0.28]))
        self.assertGreater(post[STATE_TREND_UP], 0.8)
        self.assertAlmostEqual(sum(post), 1.0, places=6)
        self.assertAlmostEqual(sum(pred), 1.0, places=6)

    def test_strict_no_lookahead_leakage(self):
        bars = _make_synthetic_bars(600, seed=11)
        train_feats = [f for f in extract_crypto_30m_features(bars[:300]) if f is not None]
        scaler = StandardScaler.fit(train_feats)
        hmm = GaussianHMM3.fit(scaler.transform(train_feats), max_iter=20)

        cutoff = 420
        mutated = [dict(b) for b in bars]
        for i in range(cutoff + 1, len(mutated)):
            mutated[i]["open"] *= 0.1
            mutated[i]["high"] *= 0.1
            mutated[i]["low"] *= 0.1
            mutated[i]["close"] *= 0.1
            mutated[i]["volume"] *= 20.0

        f_orig = [scaler.transform_one(f) for f in extract_crypto_30m_features(bars) if f is not None]
        f_mut = [scaler.transform_one(f) for f in extract_crypto_30m_features(mutated) if f is not None]
        p_orig, _ = hmm.filter_sequence(f_orig)
        p_mut, _ = hmm.filter_sequence(f_mut)

        # Indices shifted by 12 warm-up bars
        for idx in range(cutoff - 12 + 1):
            self.assertEqual(p_orig[idx], p_mut[idx])

        r_orig = run_hmm_regime_momentum(bars, hmm, scaler, warmup_bars=300)
        r_mut = run_hmm_regime_momentum(mutated, hmm, scaler, warmup_bars=300)
        entries_orig = [t for t in r_orig["trades_log"] if t["exit_idx"] <= cutoff]
        entries_mut = [t for t in r_mut["trades_log"] if t["exit_idx"] <= cutoff]
        self.assertEqual(entries_orig, entries_mut)

    def test_next_bar_open_execution_and_fee_accounting(self):
        # Craft deterministic rising bars that trigger baseline EMA/volume buy after bar 25.
        bars = []
        t_ms = 1790000000000
        for i in range(40):
            base = 100.0 + (0.0 if i < 20 else (i - 19) * 1.5)
            bars.append({
                "open_time_ms": t_ms + i * 1800000,
                "close_time_ms": t_ms + (i + 1) * 1800000 - 1,
                "open": base,
                "high": base + 1.0,
                "low": base - 0.5,
                "close": base + 0.8,
                "volume": 100.0 if i < 22 else 250.0,
                "taker_buy_base_vol": 60.0 if i < 22 else 180.0,
            })
        res_free = run_baseline_30m(bars, warmup_bars=15, fee_bps=0.0)
        res_paid = run_baseline_30m(bars, warmup_bars=15, fee_bps=10.0)
        self.assertGreaterEqual(res_free["trades"], 1)
        self.assertGreater(res_free["total_return_pct"], res_paid["total_return_pct"])
        self.assertGreater(res_paid["trades_log"][0]["entry_idx"], 15)

    def test_causal_funding_alignment_no_future_leak(self):
        bars = [
            {"open_time_ms": 1000, "close": 100},
            {"open_time_ms": 2000, "close": 101},
            {"open_time_ms": 3000, "close": 102},
        ]
        funding = [
            {"funding_time_ms": 1000, "funding_rate": 0.0001},
            {"funding_time_ms": 2500, "funding_rate": 0.0009},
        ]
        out = attach_funding_rates_causal(bars, funding)
        self.assertEqual(out[0]["funding_rate"], 0.0001)
        self.assertEqual(out[1]["funding_rate"], 0.0001)
        self.assertEqual(out[2]["funding_rate"], 0.0009)

    def test_walk_forward_and_plain_status_no_jargon(self):
        bars = _make_synthetic_bars(1500, seed=99)
        wf = run_walk_forward_hmm(bars, mode="hmm_mom", train_bars=600, test_bars=300, em_max_iter=20)
        self.assertGreaterEqual(wf.folds, 2)
        self.assertIsNotNone(wf.latest_post_probs)
        self.assertIsNotNone(wf.latest_next_probs)

        text = format_plain_status(wf.latest_post_probs, wf.latest_next_probs)
        self.assertIn("当前大概率处于", text)
        for banned in ("HMM", "Baum-Welch", "Sidecar", "影子账本", "Viterbi", "独立侧车"):
            self.assertNotIn(banned, text)

    def test_prefit_folds_matches_inline_walk_forward_exactly(self):
        bars = _make_synthetic_bars(1500, seed=123)
        prefit = fit_walk_forward_models(bars, use_funding=False, train_bars=600, test_bars=300, em_max_iter=20)
        wf_inline = run_walk_forward_hmm(bars, mode="hmm_mom", train_bars=600, test_bars=300, em_max_iter=20)
        wf_prefit = run_walk_forward_hmm(
            bars, mode="hmm_mom", train_bars=600, test_bars=300, em_max_iter=20, prefit_folds=prefit
        )
        self.assertEqual(wf_inline.folds, wf_prefit.folds)
        self.assertEqual(wf_inline.total_return_pct, wf_prefit.total_return_pct)
        self.assertEqual(wf_inline.max_drawdown_pct, wf_prefit.max_drawdown_pct)
        self.assertEqual(wf_inline.fold_returns_pct, wf_prefit.fold_returns_pct)
        self.assertEqual(wf_inline.trades, wf_prefit.trades)


if __name__ == "__main__":
    unittest.main()
