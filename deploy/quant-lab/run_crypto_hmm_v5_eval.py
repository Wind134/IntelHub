"""CLI runner: evaluate V5 Markov + real IntelHub news & crypto flow fusion (Oct 20 - Dec 27)."""

from __future__ import annotations

import json
import os
import sys
import time
from datetime import datetime, timezone
from typing import Any, Dict

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from crypto_fetch import fetch_crypto_dataset
from markov_hmm_v5 import run_v5_window_eval, score_intel_event

CACHE_DIR = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_30m_cache"
SIGNALS_JSON = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\intel_real_signals.json"
OUT_JSON = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_hmm_v5_results.json"


def _iso_ms(ms: int) -> str:
    return datetime.fromtimestamp(ms / 1000.0, tz=timezone.utc).strftime("%Y-%m-%d %H:%M UTC")


def main() -> None:
    t0 = time.time()
    with open(SIGNALS_JSON, "r", encoding="utf-8") as fh:
        payload = json.load(fh)
    raw_events = payload["events"]
    cap_rows = payload["cap_crypto_history"]

    scored_cnt = sum(1 for e in raw_events if score_intel_event(e) is not None)
    eval_start_ms = int(datetime(2026, 10, 20, 8, 0, tzinfo=timezone.utc).timestamp() * 1000)
    cap_start_ms = int(datetime(2026, 12, 17, 16, 0, tzinfo=timezone.utc).timestamp() * 1000)
    print(f"Loaded {len(raw_events)} real events (relevant+scored={scored_cnt}), {len(cap_rows)} cap_crypto_history rows")

    report: Dict[str, Any] = {
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
        "events_total": len(raw_events),
        "events_relevant_scored": scored_cnt,
        "cap_rows_total": len(cap_rows),
        "window_4h_68d": {},
        "window_30m_68d": {},
        "micro_10d_capflow": {},
    }

    symbols = ["BTCUSDT", "ETHUSDT", "SOLUSDT"]
    modes = ("v4_tech_only", "v5_news_shield", "v5_news_fusion", "v5_sniper_strict")

    for sym in symbols:
        # Fresh bars covering >= 60d warmup before Oct 20 through Dec 27 2026
        bars_4h = fetch_crypto_dataset(sym, interval="4h", bars_count=900, cache_dir=CACHE_DIR, include_funding=False)
        bars_30m = fetch_crypto_dataset(sym, interval="30m", bars_count=6500, cache_dir=CACHE_DIR, include_funding=False)

        print(f"\n=== {sym} 4H ({_iso_ms(eval_start_ms)} -> {_iso_ms(int(bars_4h[-1]['close_time_ms']))}) ===")
        res4: Dict[str, Any] = {}
        for mode in modes:
            m = run_v5_window_eval(bars_4h, sym, raw_events, eval_start_ms, mode=mode, timeframe="4h")
            res4[mode] = {k: v for k, v in m.items() if k != "trades_log"}
            print(
                f"  [{mode:16s}] wr={m['win_rate_pct']:5.1f}% pf={m['profit_factor']:4.2f} "
                f"avgW={m['avg_win_pct']:+5.2f}% avgL={m['avg_loss_pct']:+6.2f}% "
                f"ret={m['total_return_pct']:+6.2f}% (BH {m['buy_hold_pct']:+6.2f}%) "
                f"dd={m['max_drawdown_pct']:5.2f}% n={m['trades']:2d} blk={m['blocked_count']:2d}"
            )
            if mode == "v5_news_shield" and m["blocked_cases"]:
                for bc in m["blocked_cases"][:3]:
                    print(f"    blocked {_iso_ms(bc['close_time_ms'])} @{bc['price']} fwd24h={bc['fwd_24h_pct']:+.2f}% | {bc['headline'][:42]}")
        report["window_4h_68d"][sym] = res4

        print(f"=== {sym} 30m-MTF ({_iso_ms(eval_start_ms)} -> {_iso_ms(int(bars_30m[-1]['close_time_ms']))}) ===")
        res30: Dict[str, Any] = {}
        for mode in modes:
            m = run_v5_window_eval(bars_30m, sym, raw_events, eval_start_ms, mode=mode, timeframe="30m")
            res30[mode] = {k: v for k, v in m.items() if k != "trades_log"}
            print(
                f"  [{mode:16s}] wr={m['win_rate_pct']:5.1f}% pf={m['profit_factor']:4.2f} "
                f"avgW={m['avg_win_pct']:+5.2f}% avgL={m['avg_loss_pct']:+6.2f}% "
                f"ret={m['total_return_pct']:+6.2f}% (BH {m['buy_hold_pct']:+6.2f}%) "
                f"dd={m['max_drawdown_pct']:5.2f}% n={m['trades']:2d} blk={m['blocked_count']:2d}"
            )
        report["window_30m_68d"][sym] = res30

        print(f"=== {sym} 10d Micro-Ablation w/ cap_crypto_history ===")
        res10: Dict[str, Any] = {}
        for mode in ("v4_tech_only", "v5_news_fusion", "v5_news_plus_capflow"):
            m = run_v5_window_eval(
                bars_30m, sym, raw_events, cap_start_ms, mode=mode, timeframe="30m", cap_rows=cap_rows
            )
            res10[mode] = {k: v for k, v in m.items() if k != "trades_log"}
            print(
                f"  [{mode:21s}] wr={m['win_rate_pct']:5.1f}% pf={m['profit_factor']:4.2f} "
                f"ret={m['total_return_pct']:+6.2f}% (BH {m['buy_hold_pct']:+6.2f}%) dd={m['max_drawdown_pct']:5.2f}% n={m['trades']:2d}"
            )
        report["micro_10d_capflow"][sym] = res10

    report["elapsed_sec"] = round(time.time() - t0, 2)
    os.makedirs(os.path.dirname(OUT_JSON), exist_ok=True)
    with open(OUT_JSON, "w", encoding="utf-8") as fh:
        json.dump(report, fh, ensure_ascii=False, indent=2)
    print(f"\n=== Done in {report['elapsed_sec']}s -> {OUT_JSON} ===")


if __name__ == "__main__":
    main()
