"""CLI runner: V1 vs V2 (365d apples-to-apples) and V2 3-year full-cycle (4H) evaluation."""

from __future__ import annotations

import json
import os
import sys
import time
from datetime import datetime, timezone
from typing import Any, Dict, List

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from crypto_fetch import fetch_crypto_dataset
from markov_hmm import (
    GaussianHMM3,
    STATE_LABELS_ZH,
    StandardScaler,
    fit_walk_forward_models,
    format_plain_status,
    run_walk_forward_hmm,
)
from markov_hmm_v2 import (
    check_v2_plateau,
    extract_asymmetric_4h_features,
    fit_v2_4h_folds,
    fit_v2_mtf_folds,
    resample_30m_to_4h_causal,
    run_v2_4h_walk_forward,
    run_v2_mtf_walk_forward,
)

DEFAULT_CACHE_DIR = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_30m_cache"
DEFAULT_OUT_JSON = r"C:\Users\Ping\.gemini\antigravity\brain\d450c4d4-d902-458d-bd13-af7ad55ad379\scratch\crypto_hmm_v2_results.json"


def _iso_utc(ms: int) -> str:
    return datetime.fromtimestamp(ms / 1000.0, tz=timezone.utc).strftime("%Y-%m-%d %H:%M UTC")


def _compound_pct(rets_pct: List[float]) -> float:
    eq = 1.0
    for r in rets_pct:
        eq *= 1.0 + r / 100.0
    return round((eq - 1.0) * 100.0, 2)


def _phase_breakdown(results: Dict[str, Any], ref_key: str, threshold: float = 3.0) -> Dict[str, Any]:
    ref_folds = results[ref_key]["fold_details"]
    buckets: Dict[str, List[int]] = {"bull": [], "chop": [], "bear": []}
    for i, fd in enumerate(ref_folds):
        bh = float(fd["buy_hold_pct"])
        if bh > threshold:
            buckets["bull"].append(i)
        elif bh < -threshold:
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
        for label, data in results.items():
            rets = [float(data["fold_details"][i]["return_pct"]) for i in idxs]
            row[label] = {
                "avg_return_pct": round(sum(rets) / len(rets), 2),
                "compound_return_pct": _compound_pct(rets),
                "win_folds": sum(1 for r in rets if r > 0),
            }
        out[phase] = row
    return out


def _result_dict(wf: Any) -> Dict[str, Any]:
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
        "positive_fold_ratio": wf.positive_fold_ratio,
        "fold_returns_pct": wf.fold_returns_pct,
        "fold_details": wf.fold_details,
    }


def _summarize_live_4h(bars_4h: List[Dict[str, Any]], temp: float = 2.0) -> Dict[str, Any]:
    feats = extract_asymmetric_4h_features(bars_4h)
    train_rows = [f for f in feats[-360:] if f is not None]
    scaler = StandardScaler.fit(train_rows)
    hmm = GaussianHMM3.fit(scaler.transform(train_rows), max_iter=35)
    post = None
    pred = None
    for f in feats[-48:]:
        if f is not None:
            post, pred = hmm.filter_step(post, scaler.transform_one(f), temp=temp)
    assert post is not None and pred is not None
    return {
        "as_of": _iso_utc(int(bars_4h[-1]["close_time_ms"])),
        "close": float(bars_4h[-1]["close"]),
        "probs": {STATE_LABELS_ZH[i]: round(post[i] * 100, 1) for i in range(3)},
        "next_probs": {STATE_LABELS_ZH[i]: round(pred[i] * 100, 1) for i in range(3)},
        "plain_status": format_plain_status(post, pred),
        "transition_matrix": [[round(v, 3) for v in row] for row in hmm.trans],
    }


def main() -> None:
    t0 = time.time()
    symbols = ["BTCUSDT", "ETHUSDT", "SOLUSDT"]
    fee_bps = 10.0

    report: Dict[str, Any] = {
        "generated_at": datetime.now(timezone.utc).strftime("%Y-%m-%d %H:%M:%S UTC"),
        "fee_bps_per_side": fee_bps,
        "part_a_365d_mtf": {},
        "part_b_3y_4h": {},
    }

    print("========== PART A: 365d V1 vs V2 MTF (BTC/ETH/SOL cached 30m) ==========")
    for sym in symbols:
        bars_30m = fetch_crypto_dataset(
            sym, interval="30m", bars_count=17520, cache_dir=DEFAULT_CACHE_DIR, include_funding=True
        )
        bars_4h, closed_map = resample_30m_to_4h_causal(bars_30m)
        feats_4h = extract_asymmetric_4h_features(bars_4h)
        cache_tuple = (bars_4h, closed_map, feats_4h)

        # Apples-to-apples folds: train=2880 (60d), test=960 (20d)
        v1_prefit = fit_walk_forward_models(bars_30m, use_funding=False, train_bars=2880, test_bars=960, em_max_iter=25)
        v2_prefit = fit_v2_mtf_folds(bars_30m, bars_4h, feats_4h, train_bars_30m=2880, test_bars_30m=960, train_window_4h=360, em_max_iter=30)

        res: Dict[str, Any] = {}
        res["v1_baseline"] = _result_dict(run_walk_forward_hmm(
            bars_30m, mode="baseline", train_bars=2880, test_bars=960, fee_bps=fee_bps
        ))
        res["v1_hmm_30m"] = _result_dict(run_walk_forward_hmm(
            bars_30m, mode="hmm_mom", train_bars=2880, test_bars=960, fee_bps=fee_bps, prefit_folds=v1_prefit
        ))
        res["v2_base_mtf"] = _result_dict(run_v2_mtf_walk_forward(
            bars_30m, mode="v2_base_mtf", train_bars_30m=2880, test_bars_30m=960, fee_bps=fee_bps, bars_4h_cache=cache_tuple
        ))
        res["v2_hmm_mtf"] = _result_dict(run_v2_mtf_walk_forward(
            bars_30m, mode="v2_hmm_mtf", train_bars_30m=2880, test_bars_30m=960, fee_bps=fee_bps,
            prefit_folds=v2_prefit, bars_4h_cache=cache_tuple
        ))
        phases = _phase_breakdown(res, ref_key="v1_baseline", threshold=4.0)

        print(f"--- {sym} ({_iso_utc(int(bars_30m[2880]['open_time_ms']))} -> {_iso_utc(int(bars_30m[-1]['close_time_ms']))}) ---")
        for k in ("v1_baseline", "v1_hmm_30m", "v2_base_mtf", "v2_hmm_mtf"):
            d = res[k]
            print(
                f"  [{k:12s}] folds={d['folds']:2d} ret={d['total_return_pct']:+6.2f}% (BH {d['buy_hold_pct']:+6.2f}%) "
                f"dd={d['max_drawdown_pct']:5.2f}% calmar={d['calmar']:5.2f} sharpe={d['sharpe']:5.2f} "
                f"trades={d['trades']:3d} wr={d['win_rate_pct']:4.1f}% pf={d['profit_factor']:4.2f}"
            )
        for ph in ("bull", "chop", "bear"):
            p = phases[ph]
            if p["folds"] == 0:
                continue
            print(
                f"    phase[{ph:4s}] ({p['folds']:2d}f, avgBH={p['avg_buy_hold_pct']:+6.2f}%): "
                f"v1_b={p['v1_baseline']['avg_return_pct']:+5.2f}% | v1_h={p['v1_hmm_30m']['avg_return_pct']:+5.2f}% | "
                f"v2_b={p['v2_base_mtf']['avg_return_pct']:+5.2f}% | v2_h={p['v2_hmm_mtf']['avg_return_pct']:+5.2f}%"
            )

        report["part_a_365d_mtf"][sym] = {
            "span_start": _iso_utc(int(bars_30m[2880]["open_time_ms"])),
            "span_end": _iso_utc(int(bars_30m[-1]["close_time_ms"])),
            "results": res,
            "phases": phases,
        }

    print("\n========== PART B: 3-Year (1095d) 4H Full Cycle (2024-2026) ==========")
    for sym in symbols:
        bars_4h = fetch_crypto_dataset(
            sym, interval="4h", bars_count=6570, cache_dir=DEFAULT_CACHE_DIR, include_funding=False
        )
        print(f"--- {sym} loaded {len(bars_4h)} 4H bars ({_iso_utc(int(bars_4h[0]['open_time_ms']))} -> {_iso_utc(int(bars_4h[-1]['close_time_ms']))}) ---")
        prefit = fit_v2_4h_folds(bars_4h, train_bars_4h=360, test_bars_4h=180, em_max_iter=30)

        res4: Dict[str, Any] = {}
        res4["v2_base_4h"] = _result_dict(run_v2_4h_walk_forward(
            bars_4h, mode="v2_base_4h", train_bars_4h=360, test_bars_4h=180, fee_bps=fee_bps
        ))
        res4["v2_hmm_4h"] = _result_dict(run_v2_4h_walk_forward(
            bars_4h, mode="v2_hmm_4h", train_bars_4h=360, test_bars_4h=180, fee_bps=fee_bps, prefit_folds=prefit
        ))
        phases4 = _phase_breakdown(res4, ref_key="v2_base_4h", threshold=5.0)
        plateau4 = check_v2_plateau(bars_4h, prefit_folds=prefit, fee_bps=fee_bps)
        live4 = _summarize_live_4h(bars_4h)

        # Yearly breakdown by fold end_ms year
        yearly: Dict[str, Dict[str, Any]] = {}
        for idx, fd in enumerate(res4["v2_base_4h"]["fold_details"]):
            yr = datetime.fromtimestamp(fd["end_ms"] / 1000.0, tz=timezone.utc).strftime("%Y")
            slot = yearly.setdefault(yr, {"folds": 0, "bh": [], "base": [], "hmm": []})
            slot["folds"] += 1
            slot["bh"].append(fd["buy_hold_pct"])
            slot["base"].append(fd["return_pct"])
            slot["hmm"].append(res4["v2_hmm_4h"]["fold_details"][idx]["return_pct"])
        yearly_summary = {
            yr: {
                "folds": v["folds"],
                "bh_pct": _compound_pct(v["bh"]),
                "v2_base_4h_pct": _compound_pct(v["base"]),
                "v2_hmm_4h_pct": _compound_pct(v["hmm"]),
            }
            for yr, v in sorted(yearly.items())
        }

        for k in ("v2_base_4h", "v2_hmm_4h"):
            d = res4[k]
            print(
                f"  [{k:12s}] folds={d['folds']:2d} ret={d['total_return_pct']:+7.2f}% (BH {d['buy_hold_pct']:+7.2f}%) "
                f"dd={d['max_drawdown_pct']:5.2f}% calmar={d['calmar']:5.2f} sharpe={d['sharpe']:5.2f} "
                f"trades={d['trades']:3d} wr={d['win_rate_pct']:4.1f}% pf={d['profit_factor']:4.2f}"
            )
        for ph in ("bull", "chop", "bear"):
            p = phases4[ph]
            if p["folds"] == 0:
                continue
            print(
                f"    phase[{ph:4s}] ({p['folds']:2d}f, avgBH={p['avg_buy_hold_pct']:+6.2f}%): "
                f"v2_base={p['v2_base_4h']['avg_return_pct']:+5.2f}% | v2_hmm={p['v2_hmm_4h']['avg_return_pct']:+5.2f}%"
            )
        for yr, ys in yearly_summary.items():
            print(f"    year[{yr}] ({ys['folds']:2d}f): BH={ys['bh_pct']:+7.2f}% | v2_base={ys['v2_base_4h_pct']:+7.2f}% | v2_hmm={ys['v2_hmm_4h_pct']:+7.2f}%")
        print(
            f"  [plateau 4H  ] pass={plateau4['plateau_passed']} pos={plateau4['positive_ratio']*100:.0f}% "
            f"mean_ret={plateau4['mean_return_pct']:+.2f}% range=[{plateau4['min_return_pct']:+.2f}%, {plateau4['max_return_pct']:+.2f}%]"
        )
        print(f"  [LIVE 4H     ] {live4['as_of']} close={live4['close']} | {live4['plain_status']}")

        report["part_b_3y_4h"][sym] = {
            "bars": len(bars_4h),
            "span_start": _iso_utc(int(bars_4h[0]["open_time_ms"])),
            "span_end": _iso_utc(int(bars_4h[-1]["close_time_ms"])),
            "results": res4,
            "phases": phases4,
            "yearly": yearly_summary,
            "plateau": plateau4,
            "latest_state": live4,
        }

    report["elapsed_sec"] = round(time.time() - t0, 2)
    os.makedirs(os.path.dirname(DEFAULT_OUT_JSON), exist_ok=True)
    with open(DEFAULT_OUT_JSON, "w", encoding="utf-8") as fh:
        json.dump(report, fh, ensure_ascii=False, indent=2)
    print(f"\n=== Done in {report['elapsed_sec']}s -> {DEFAULT_OUT_JSON} ===")


if __name__ == "__main__":
    main()
