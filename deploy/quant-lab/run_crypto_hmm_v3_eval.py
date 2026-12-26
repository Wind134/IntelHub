"""CLI runner: evaluate V3 high-win-rate Markov strategies on cached 3-year 4H & 365d 30m data."""

from __future__ import annotations

import json
import os
import sys
import time
from datetime import datetime, timezone
from typing import Any, Dict, List

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from crypto_fetch import fetch_crypto_dataset
from markov_hmm_v2 import fit_v2_4h_folds, run_v2_4h_walk_forward
from markov_hmm_v3 import check_v3_plateau, run_v3_4h_walk_forward, run_v3_mtf_walk_forward

DEFAULT_CACHE_DIR = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_30m_cache"
DEFAULT_OUT_JSON = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_hmm_v3_results.json"


def _compound_pct(rets_pct: List[float]) -> float:
    eq = 1.0
    for r in rets_pct:
        eq *= 1.0 + r / 100.0
    return round((eq - 1.0) * 100.0, 2)


def _v3_dict(wf: Any) -> Dict[str, Any]:
    return {
        "folds": wf.folds,
        "total_return_pct": wf.total_return_pct,
        "buy_hold_pct": wf.buy_hold_pct,
        "max_drawdown_pct": wf.max_drawdown_pct,
        "calmar": wf.calmar,
        "sharpe": wf.sharpe,
        "trades": wf.trades,
        "win_rate_pct": wf.win_rate_pct,
        "profit_factor": wf.profit_factor,
        "avg_win_pct": getattr(wf, "avg_win_pct", 0.0),
        "avg_loss_pct": getattr(wf, "avg_loss_pct", 0.0),
        "payoff_ratio": getattr(wf, "payoff_ratio", 0.0),
        "positive_fold_ratio": wf.positive_fold_ratio,
        "fold_details": wf.fold_details,
    }


def _yearly_breakdown(res_map: Dict[str, Any]) -> Dict[str, Any]:
    ref = res_map["v3_hmm_rev"]["fold_details"]
    buckets: Dict[str, Dict[str, List[float]]] = {}
    for idx, fd in enumerate(ref):
        yr = datetime.fromtimestamp(fd["end_ms"] / 1000.0, tz=timezone.utc).strftime("%Y")
        slot = buckets.setdefault(yr, {"bh": []})
        slot["bh"].append(fd["buy_hold_pct"])
        for label, data in res_map.items():
            slot.setdefault(label, []).append(data["fold_details"][idx]["return_pct"])
    return {
        yr: {k: _compound_pct(vs) for k, vs in slot.items()}
        for yr, slot in sorted(buckets.items())
    }


def main() -> None:
    t0 = time.time()
    symbols = ["BTCUSDT", "ETHUSDT", "SOLUSDT"]
    fee_bps = 10.0

    report: Dict[str, Any] = {
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
        "fee_bps_per_side": fee_bps,
        "symbols": {},
        "mtf_365d": {},
    }

    for sym in symbols:
        bars_4h = fetch_crypto_dataset(sym, interval="4h", bars_count=6570, cache_dir=DEFAULT_CACHE_DIR, include_funding=False)
        prefit = fit_v2_4h_folds(bars_4h, train_bars_4h=360, test_bars_4h=180, em_max_iter=30)

        res: Dict[str, Any] = {}
        res["v2_hmm_4h"] = _v3_dict(run_v2_4h_walk_forward(bars_4h, mode="v2_hmm_4h", fee_bps=fee_bps, prefit_folds=prefit))
        for mode in ("v3_base_rev", "v3_hmm_rev", "v3_base_dip", "v3_hmm_dip", "v3_hmm_wf_opt"):
            res[mode] = _v3_dict(run_v3_4h_walk_forward(bars_4h, mode=mode, fee_bps=fee_bps, prefit_folds=prefit))

        print(f"=== {sym} (3-Year 4H, 35 rolling 30d OOS folds, BH={res['v3_hmm_rev']['buy_hold_pct']:+.2f}%) ===")
        for label, d in res.items():
            print(
                f"  [{label:14s}] wr={d['win_rate_pct']:5.1f}% pf={d['profit_factor']:4.2f} "
                f"avgW={d['avg_win_pct']:+5.2f}% avgL={d['avg_loss_pct']:+6.2f}% pay={d['payoff_ratio']:4.2f} "
                f"ret={d['total_return_pct']:+7.2f}% dd={d['max_drawdown_pct']:5.2f}% trades={d['trades']:3d}"
            )

        best_mode = max(("v3_hmm_rev", "v3_hmm_dip"), key=lambda m: (res[m]["win_rate_pct"], res[m]["total_return_pct"]))
        plateau = check_v3_plateau(bars_4h, prefit_folds=prefit, mode=best_mode, fee_bps=fee_bps)
        print(
            f"  [plateau {best_mode}] pass={plateau['plateau_passed']} "
            f"wr=[{plateau['min_wr_pct']:.1f}%, {plateau['max_wr_pct']:.1f}%] "
            f"ret=[{plateau['min_return_pct']:+.2f}%, {plateau['max_return_pct']:+.2f}%]"
        )

        # Also check best V3 on 365d 30m MTF
        bars_30m = fetch_crypto_dataset(sym, interval="30m", bars_count=17520, cache_dir=DEFAULT_CACHE_DIR, include_funding=True)
        mtf = _v3_dict(run_v3_mtf_walk_forward(bars_30m, mode="v3_hmm_rev", fee_bps=fee_bps))
        print(
            f"  [mtf_365d_rev  ] wr={mtf['win_rate_pct']:5.1f}% pf={mtf['profit_factor']:4.2f} "
            f"ret={mtf['total_return_pct']:+7.2f}% dd={mtf['max_drawdown_pct']:5.2f}% trades={mtf['trades']:3d}"
        )

        report["symbols"][sym] = {
            "results": res,
            "yearly": _yearly_breakdown(res),
            "best_plateau_mode": best_mode,
            "plateau": plateau,
        }
        report["mtf_365d"][sym] = mtf

    report["elapsed_sec"] = round(time.time() - t0, 2)
    os.makedirs(os.path.dirname(DEFAULT_OUT_JSON), exist_ok=True)
    with open(DEFAULT_OUT_JSON, "w", encoding="utf-8") as fh:
        json.dump(report, fh, ensure_ascii=False, indent=2)
    print(f"\n=== Done in {report['elapsed_sec']}s -> {DEFAULT_OUT_JSON} ===")


if __name__ == "__main__":
    main()
