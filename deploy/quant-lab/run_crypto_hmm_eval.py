"""CLI runner: evaluate 3-state HMM 30m crypto strategies on real multi-month data."""

from __future__ import annotations

import argparse
import json
import os
import sys
import time
from datetime import datetime, timezone
from typing import Any, Dict, List

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from crypto_fetch import fetch_crypto_30m_dataset
from markov_hmm import (
    GaussianHMM3,
    STATE_LABELS_ZH,
    StandardScaler,
    check_hmm_plateau,
    extract_crypto_30m_features,
    fit_walk_forward_models,
    format_plain_status,
    run_walk_forward_hmm,
)

DEFAULT_CACHE_DIR = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_30m_cache"
DEFAULT_OUT_JSON = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_hmm_30m_results.json"


def _iso_utc(ms: int) -> str:
    return datetime.fromtimestamp(ms / 1000.0, tz=timezone.utc).strftime("%Y-%m-%d %H:%M UTC")


def _summarize_latest_model(bars: List[Dict[str, Any]], use_funding: bool = False) -> Dict[str, Any]:
    feats = extract_crypto_30m_features(bars, use_funding=use_funding)
    train_rows = [f for f in feats[-960:] if f is not None]
    scaler = StandardScaler.fit(train_rows)
    hmm = GaussianHMM3.fit(scaler.transform(train_rows), max_iter=35)
    post = None
    pred = None
    for f in feats[-96:]:
        if f is not None:
            post, pred = hmm.filter_step(post, scaler.transform_one(f))
    assert post is not None and pred is not None
    return {
        "as_of": _iso_utc(int(bars[-1]["close_time_ms"])),
        "close": float(bars[-1]["close"]),
        "probs": {STATE_LABELS_ZH[i]: round(post[i] * 100, 1) for i in range(3)},
        "next_probs": {STATE_LABELS_ZH[i]: round(pred[i] * 100, 1) for i in range(3)},
        "plain_status": format_plain_status(post, pred),
        "transition_matrix": [[round(v, 3) for v in row] for row in hmm.trans],
    }


def _compound_pct(rets_pct: List[float]) -> float:
    eq = 1.0
    for r in rets_pct:
        eq *= 1.0 + r / 100.0
    return round((eq - 1.0) * 100.0, 2)


def _phase_breakdown(sym_results: Dict[str, Any]) -> Dict[str, Any]:
    """Group non-overlapping OOS folds into bull (>+3%), chop ([-3%, +3%]), and bear (<-3%)."""
    ref_folds = sym_results["baseline"]["fold_details"]
    buckets: Dict[str, List[int]] = {"bull": [], "chop": [], "bear": []}
    for i, fd in enumerate(ref_folds):
        bh = float(fd["buy_hold_pct"])
        if bh > 3.0:
            buckets["bull"].append(i)
        elif bh < -3.0:
            buckets["bear"].append(i)
        else:
            buckets["chop"].append(i)

    out: Dict[str, Any] = {}
    for phase, idxs in buckets.items():
        if not idxs:
            out[phase] = {"folds": 0}
            continue
        bh_list = [float(ref_folds[i]["buy_hold_pct"]) for i in idxs]
        row: Dict[str, Any] = {
            "folds": len(idxs),
            "avg_buy_hold_pct": round(sum(bh_list) / len(bh_list), 2),
            "compound_buy_hold_pct": _compound_pct(bh_list),
        }
        for label, data in sym_results.items():
            fd_list = data["fold_details"]
            rets = [float(fd_list[i]["return_pct"]) for i in idxs]
            row[label] = {
                "avg_return_pct": round(sum(rets) / len(rets), 2),
                "compound_return_pct": _compound_pct(rets),
                "win_folds": sum(1 for r in rets if r > 0),
            }
        out[phase] = row
    return out


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="Evaluate 3-state HMM 30m crypto strategies")
    p.add_argument("--days", type=int, default=365, help="History length in days (48 bars/day)")
    p.add_argument("--symbols", type=str, default="BTCUSDT,ETHUSDT,SOLUSDT", help="Comma-separated symbols")
    p.add_argument("--train-bars", type=int, default=960, help="Rolling training window in 30m bars")
    p.add_argument("--test-bars", type=int, default=480, help="OOS evaluation fold length in 30m bars")
    p.add_argument("--fee-bps", type=float, default=10.0, help="Fee+slippage per side in bps")
    p.add_argument("--cache-dir", type=str, default=DEFAULT_CACHE_DIR)
    p.add_argument("--out", type=str, default=DEFAULT_OUT_JSON)
    p.add_argument("--include-funding", action="store_true", help="Include 4-feature funding variant (best for <=90d)")
    return p.parse_args()


def main() -> None:
    args = parse_args()
    t0 = time.time()
    symbols = [s.strip().upper() for s in args.symbols.split(",") if s.strip()]
    bars_count = args.days * 48
    train_bars = args.train_bars
    test_bars = args.test_bars
    fee_bps = args.fee_bps
    include_funding = args.include_funding or args.days <= 100

    report: Dict[str, Any] = {
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
        "config": {
            "days": args.days,
            "bars_count": bars_count,
            "train_bars": train_bars,
            "test_bars": test_bars,
            "fee_bps_per_side": fee_bps,
            "include_funding": include_funding,
        },
        "symbols": {},
    }

    for sym in symbols:
        print(f"=== Fetching & evaluating {sym} ({args.days}d / {bars_count} bars) ===")
        bars = fetch_crypto_30m_dataset(sym, bars_count=bars_count, cache_dir=args.cache_dir)
        span_start = _iso_utc(int(bars[0]["open_time_ms"]))
        span_end = _iso_utc(int(bars[-1]["close_time_ms"]))
        src = bars[-1].get("source", "unknown")
        funding_nonzero = sum(1 for b in bars if abs(float(b.get("funding_rate") or 0.0)) > 1e-12)
        print(f"  loaded {len(bars)} bars ({span_start} -> {span_end}), source={src}, funding_nonzero={funding_nonzero}")

        t_fit = time.time()
        prefit_3f = fit_walk_forward_models(
            bars, use_funding=False, train_bars=train_bars, test_bars=test_bars, em_max_iter=30
        )
        prefit_4f = None
        if include_funding:
            prefit_4f = fit_walk_forward_models(
                bars, use_funding=True, train_bars=train_bars, test_bars=test_bars, em_max_iter=30
            )
        print(f"  pre-fitted {len(prefit_3f)} rolling folds in {time.time() - t_fit:.2f}s")

        variants = [
            ("baseline", "baseline", False, None),
            ("hmm_mom_3f", "hmm_mom", False, prefit_3f),
            ("hmm_switch_3f", "hmm_switch", False, prefit_3f),
        ]
        if include_funding and prefit_4f is not None:
            variants.insert(2, ("hmm_mom_4f_funding", "hmm_mom", True, prefit_4f))

        sym_results: Dict[str, Any] = {}
        for label, mode, use_funding, prefit in variants:
            wf = run_walk_forward_hmm(
                bars,
                mode=mode,
                use_funding=use_funding,
                train_bars=train_bars,
                test_bars=test_bars,
                fee_bps=fee_bps,
                prefit_folds=prefit,
            )
            sym_results[label] = {
                "folds": wf.folds,
                "total_return_pct": wf.total_return_pct,
                "buy_hold_pct": wf.buy_hold_pct,
                "max_drawdown_pct": wf.max_drawdown_pct,
                "calmar": wf.calmar,
                "sharpe": wf.sharpe,
                "trades": wf.trades,
                "win_rate_pct": wf.win_rate_pct,
                "profit_factor": wf.profit_factor,
                "positive_fold_ratio": wf.positive_fold_ratio,
                "fold_returns_pct": wf.fold_returns_pct,
                "fold_details": wf.fold_details,
            }
            print(
                f"  [{label:18s}] folds={wf.folds:2d} ret={wf.total_return_pct:+6.2f}% (BH {wf.buy_hold_pct:+6.2f}%) "
                f"dd={wf.max_drawdown_pct:5.2f}% calmar={wf.calmar:5.2f} sharpe={wf.sharpe:5.2f} "
                f"trades={wf.trades:3d} wr={wf.win_rate_pct:4.1f}% pf={wf.profit_factor:4.2f} "
                f"folds+={wf.positive_fold_ratio*100:4.0f}%"
            )

        phases = _phase_breakdown(sym_results)
        for ph in ("bull", "chop", "bear"):
            p = phases[ph]
            if p["folds"] == 0:
                continue
            print(
                f"    phase[{ph:4s}] ({p['folds']:2d}f, avgBH={p['avg_buy_hold_pct']:+6.2f}%): "
                f"base={p['baseline']['avg_return_pct']:+6.2f}% | "
                f"hmm_mom={p['hmm_mom_3f']['avg_return_pct']:+6.2f}% | "
                f"hmm_sw={p['hmm_switch_3f']['avg_return_pct']:+6.2f}%"
            )

        plateau = check_hmm_plateau(
            bars,
            mode="hmm_mom",
            use_funding=False,
            train_bars=train_bars,
            test_bars=test_bars,
            prefit_folds=prefit_3f,
        )
        print(
            f"  [plateau 3f        ] pass={plateau['plateau_passed']} "
            f"pos={plateau['positive_ratio']*100:.0f}% mean_ret={plateau['mean_return_pct']:+.2f}% "
            f"range=[{plateau['min_return_pct']:+.2f}%, {plateau['max_return_pct']:+.2f}%]"
        )

        latest = _summarize_latest_model(bars, use_funding=False)
        print(f"  [LIVE] {latest['as_of']} close={latest['close']} | {latest['plain_status']}")

        report["symbols"][sym] = {
            "bars": len(bars),
            "source": src,
            "span_start": span_start,
            "span_end": span_end,
            "funding_nonzero_bars": funding_nonzero,
            "results": sym_results,
            "phases": phases,
            "plateau": plateau,
            "latest_state": latest,
        }

    report["elapsed_sec"] = round(time.time() - t0, 2)
    os.makedirs(os.path.dirname(args.out), exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as fh:
        json.dump(report, fh, ensure_ascii=False, indent=2)
    print(f"=== Done in {report['elapsed_sec']}s -> {args.out} ===")


if __name__ == "__main__":
    main()
