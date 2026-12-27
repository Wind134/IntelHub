import math
import os
import random
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from crypto_fetch import align_fng_to_bars_causal
from markov_hmm import GaussianHMM3, StandardScaler
from markov_hmm_v2 import extract_asymmetric_4h_features
from markov_hmm_v5 import (
    _eval_v5_1y_segment,
    _eval_v5_segment,
    align_crypto_cap_history_causal,
    build_intel_news_timeline,
    score_intel_event,
)


def _make_4h_bars(n: int = 420, seed: int = 12):
    rng = random.Random(seed)
    t0 = 1790035200000
    px = 50000.0
    bars = []
    for i in range(n):
        ret = 0.002 * math.sin(i / 10.0) + rng.gauss(0.0, 0.011)
        o = px
        c = max(100.0, o * math.exp(ret))
        h = max(o, c) * (1.0 + abs(rng.gauss(0.004, 0.002)))
        l = min(o, c) * (1.0 - abs(rng.gauss(0.004, 0.002)))
        v = rng.uniform(500, 1500)
        bars.append({
            "open_time_ms": t0 + i * 14400000,
            "close_time_ms": t0 + (i + 1) * 14400000 - 1,
            "open": o,
            "high": h,
            "low": l,
            "close": c,
            "volume": v,
            "taker_buy_base_vol": v * (0.58 if ret > 0 else 0.42),
        })
        px = c
    return bars


class TestMarkovHMMV5(unittest.TestCase):
    def test_score_intel_event_polarity_and_scope(self):
        bull = score_intel_event({
            "id": 1,
            "category": "finance",
            "score": 9,
            "zh_title": "比特币现货ETF单日大额净流入获批增持",
            "published_at": 1000,
            "created_at": 1000,
        })
        self.assertIsNotNone(bull)
        self.assertIn("BTC", bull["scopes"])
        self.assertGreater(bull["polarity"], 0.5)

        bear = score_intel_event({
            "id": 2,
            "category": "world",
            "score": 8,
            "zh_title": "某加密平台遭黑客攻击被盗引发爆仓清算恐慌",
            "published_at": 1000,
            "created_at": 1000,
        })
        self.assertIsNotNone(bear)
        self.assertIn("CRYPTO_ALL", bear["scopes"])
        self.assertLess(bear["polarity"], -0.5)

        irrelevant = score_intel_event({
            "id": 3,
            "category": "bigtech",
            "score": 7,
            "zh_title": "某手机厂商推出新款配色耳机",
            "published_at": 1000,
            "created_at": 1000,
        })
        self.assertIsNone(irrelevant)

    def test_news_timeline_uses_max_published_and_created_at(self):
        t0 = 1790035200
        bars = [
            {"open_time_ms": t0 * 1000, "close_time_ms": (t0 + 14400) * 1000 - 1},
            {"open_time_ms": (t0 + 14400) * 1000, "close_time_ms": (t0 + 28800) * 1000 - 1},
        ]
        # Published during bar 0, but ingested (created_at) during bar 1 -> MUST NOT appear in bar 0!
        events = [{
            "id": 9,
            "category": "finance",
            "score": 9,
            "zh_title": "比特币遭遇大规模爆仓清算暴跌",
            "published_at": t0 + 1000,
            "created_at": t0 + 20000,
        }]
        tl = build_intel_news_timeline(bars, "BTCUSDT", events, half_life_hours=12.0)
        self.assertEqual(tl[0]["active_count"], 0)
        self.assertEqual(tl[0]["news_shock"], 0.0)
        self.assertEqual(tl[1]["active_count"], 1)
        self.assertGreater(tl[1]["news_shock"], 0.0)

    def test_cap_history_causal_cst_alignment(self):
        # 2026-12-20 08:00 CST == 2026-12-20 00:00 UTC -> visible at 01:00 UTC
        from datetime import datetime, timezone
        ts_00 = int(datetime(2026, 12, 20, 0, 0, tzinfo=timezone.utc).timestamp() * 1000)
        bars = [
            {"open_time_ms": ts_00, "close_time_ms": ts_00 + 1800000 - 1},
            {"open_time_ms": ts_00 + 3600000, "close_time_ms": ts_00 + 5400000 - 1},
        ]
        cap = [{
            "symbol": "BTC",
            "bucket_time": "2026-12-20 08:00",
            "total_oi_usd": 1000.0,
            "okx_funding_annual": 5.0,
            "okx_taker_net_usd": 123.0,
            "updated_at": ts_00 // 1000 + 600,
        }]
        out = align_crypto_cap_history_causal(bars, "BTCUSDT", cap)
        self.assertIsNone(out[0])
        self.assertIsNotNone(out[1])
        self.assertEqual(out[1]["okx_taker_net_usd"], 123.0)

    def test_strict_no_lookahead_leakage_v5(self):
        bars = _make_4h_bars(420, seed=17)
        feats = extract_asymmetric_4h_features(bars)
        train = [f for f in feats[:200] if f is not None]
        scaler = StandardScaler.fit(train)
        hmm = GaussianHMM3.fit(scaler.transform(train), max_iter=15)

        cutoff = 310
        cut_ts = int(bars[cutoff]["close_time_ms"] // 1000)
        events_base = [{
            "id": 1,
            "category": "finance",
            "score": 8,
            "zh_title": "比特币现货ETF净流入利好",
            "published_at": cut_ts - 7200,
            "created_at": cut_ts - 7200,
        }]
        events_mut = list(events_base) + [{
            "id": 2,
            "category": "world",
            "score": 10,
            "zh_title": "比特币黑客暴跌崩盘清算",
            "published_at": cut_ts + 3600,
            "created_at": cut_ts + 3600,
        }]
        mut_bars = [dict(b) for b in bars]
        for i in range(cutoff + 1, len(mut_bars)):
            mut_bars[i]["open"] *= 0.2
            mut_bars[i]["high"] *= 0.2
            mut_bars[i]["low"] *= 0.2
            mut_bars[i]["close"] *= 0.2

        tl1 = build_intel_news_timeline(bars, "BTCUSDT", events_base)
        tl2 = build_intel_news_timeline(mut_bars, "BTCUSDT", events_mut)
        self.assertEqual(tl1[: cutoff + 1], tl2[: cutoff + 1])

        r1 = _eval_v5_segment(bars, tl1, None, 200, len(bars), hmm, scaler, feats, None, None, "v5_news_fusion")
        r2 = _eval_v5_segment(mut_bars, tl2, None, 200, len(mut_bars), hmm, scaler, extract_asymmetric_4h_features(mut_bars), None, None, "v5_news_fusion")
        t1 = [t for t in r1["trades_log"] if t["exit_idx"] <= cutoff]
        t2 = [t for t in r2["trades_log"] if t["exit_idx"] <= cutoff]
        self.assertEqual(t1, t2)

    def test_fng_causal_24h_lag_and_coin_only_filter(self):
        day_ms = 24 * 3600 * 1000
        fng = [
            {"ts_ms": 100 * day_ms, "value": 20.0},
            {"ts_ms": 101 * day_ms, "value": 80.0},
        ]
        bars = [
            {"open_time_ms": 100 * day_ms + 3600 * 1000, "close_time_ms": 100 * day_ms + 5 * 3600 * 1000},
            {"open_time_ms": 101 * day_ms, "close_time_ms": 101 * day_ms + 4 * 3600 * 1000},
        ]
        out = align_fng_to_bars_causal(bars, fng, settle_lag_ms=day_ms)
        self.assertIsNone(out[0])
        self.assertEqual(out[1]["value"], 20.0)

        macro_only_ev = [{
            "id": 77,
            "category": "world",
            "score": 9,
            "zh_title": "中东导弹袭击油轮冲突升级",
            "published_at": 100 * 86400,
            "created_at": 100 * 86400,
        }]
        tl_all = build_intel_news_timeline(bars, "BTCUSDT", macro_only_ev, coin_only=False)
        tl_coin = build_intel_news_timeline(bars, "BTCUSDT", macro_only_ev, coin_only=True)
        self.assertGreater(tl_all[1]["news_shock"], 0.0)
        self.assertEqual(tl_coin[1]["news_shock"], 0.0)

    def test_v5_1y_fng_coin_news_strict_no_lookahead(self):
        bars = _make_4h_bars(420, seed=29)
        feats = extract_asymmetric_4h_features(bars)
        train = [f for f in feats[:200] if f is not None]
        scaler = StandardScaler.fit(train)
        hmm = GaussianHMM3.fit(scaler.transform(train), max_iter=15)
        cutoff = 310
        base_ts = int(bars[0]["open_time_ms"])
        fng = [{"ts_ms": base_ts + i * 86400000, "value": 30.0} for i in range(80)]
        fng_mut = [dict(r) for r in fng]
        cut_ms = int(bars[cutoff]["close_time_ms"])
        for r in fng_mut:
            if r["ts_ms"] > cut_ms:
                r["value"] = 99.0
        mut_bars = [dict(b) for b in bars]
        for i in range(cutoff + 1, len(mut_bars)):
            mut_bars[i]["open"] *= 0.2
            mut_bars[i]["high"] *= 0.2
            mut_bars[i]["low"] *= 0.2
            mut_bars[i]["close"] *= 0.2

        tl1 = build_intel_news_timeline(bars, "BTCUSDT", [], coin_only=True)
        tl2 = build_intel_news_timeline(mut_bars, "BTCUSDT", [], coin_only=True)
        ft1 = align_fng_to_bars_causal(bars, fng)
        ft2 = align_fng_to_bars_causal(mut_bars, fng_mut)
        r1 = _eval_v5_1y_segment(bars, feats, ft1, tl1, 200, len(bars), hmm, scaler, "v5_fng_plus_coin_news")
        r2 = _eval_v5_1y_segment(mut_bars, extract_asymmetric_4h_features(mut_bars), ft2, tl2, 200, len(mut_bars), hmm, scaler, "v5_fng_plus_coin_news")
        self.assertEqual(
            [t for t in r1["trades_log"] if t["exit_idx"] <= cutoff],
            [t for t in r2["trades_log"] if t["exit_idx"] <= cutoff],
        )


if __name__ == "__main__":
    unittest.main()
