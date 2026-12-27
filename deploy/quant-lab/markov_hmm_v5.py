"""V5 Markov + IntelHub real news sentiment & hourly crypto capital flow fusion engine."""

from __future__ import annotations

import math
import re
from datetime import datetime, timedelta, timezone
from typing import Any, Dict, List, Sequence, Tuple

from crypto_fetch import align_fng_to_bars_causal
from markov_hmm import (
    GaussianHMM3,
    STATE_HIGH_RISK,
    STATE_TREND_UP,
    StandardScaler,
    _atr,
    _clamp,
    _ema,
)
from markov_hmm_v2 import (
    _flow_per_bar,
    extract_asymmetric_4h_features,
    resample_30m_to_4h_causal,
)
from markov_hmm_v3 import _compute_v3_metrics, _rsi

_COIN_PATTERNS = {
    "BTC": re.compile(r"\bbtc\b|\bbitcoin\b|比特币", re.I),
    "ETH": re.compile(r"\beth\b|\bethereum\b|以太坊", re.I),
    "SOL": re.compile(r"\bsol\b|\bsolana\b", re.I),
}
_CRYPTO_ALL_RE = re.compile(
    r"\bcrypto\b|加密|数字货币|稳定币|\busdt\b|\busdc\b|\bdefi\b|币圈|币安|\bbinance\b|\bcoinbase\b|\bokx\b|\bmicrostrategy\b|\bstrategy\b.*btc",
    re.I,
)
_MACRO_RE = re.compile(
    r"\bfed\b|\bfomc\b|美联储|降息|加息|\bcpi\b|通胀|关税|\btariff\b|\bwar\b|战争|袭击|导弹|击中|冲突|制裁|\bsanction\b|\bnasdaq\b|纳指|标普|\bvix\b|衰退|\brecession\b|流动性|美债",
    re.I,
)

_BULL_TERMS = (
    "etf inflow", "inflow", "净流入", "净申购", "获批", "approved", "approval",
    "降息", "rate cut", "回购", "buyback", "增持", "加仓", "accumulate", "accumulating",
    "突破", "新高", "all-time high", "rally", "surge", "adoption", "采用", "合作",
    "利好", "bullish", "dovish", "鸽派", "刺激", "stimulus", "牌照", "license",
    "合规", "买入", "boost", "beat", "超预期", "升级", "上线",
)
_BEAR_TERMS = (
    "黑客", "hack", "hacked", "exploit", "被盗", "漏洞", "清算", "爆仓", "liquidation",
    "暴跌", "崩盘", "crash", "plunge", "selloff", "抛售", "抛压", "净流出", "outflow",
    "诉讼", "lawsuit", "起诉", "监管打击", "禁令", "ban", "crackdown", "破产", "bankrupt",
    "违约", "default", "加息", "rate hike", "鹰派", "hawkish", "关税", "tariff",
    "战争", "袭击", "击中", "导弹", "冲突升级", "制裁", "sanction", "利空", "bearish",
    "欺诈", "fraud", "调查", "investigation", "暂停提币", "脱锚", "depeg", "恐慌", "panic",
)


def _count_term_hits(text_lower: str, terms: Sequence[str]) -> int:
    hits = 0
    for term in terms:
        if term in text_lower:
            hits += 1
    return hits


def score_intel_event(ev: Dict[str, Any]) -> Dict[str, Any] | None:
    """Deterministically score one IntelHub event into causal sentiment & scope metadata.

    Visibility strictly uses max(published_at, created_at) * 1000 so delayed ingestion
    never leaks into earlier candles.
    """
    score = int(ev.get("score") or 0)
    if score < 6:
        return None
    title = (ev.get("zh_title") or ev.get("raw_title") or "").strip()
    summary = (ev.get("summary") or "").strip()
    impact = (ev.get("impact_analysis") or "").strip()
    raw_title = (ev.get("raw_title") or "").strip()
    combined = f"{title} {title} {raw_title} {summary} {impact}"
    if not combined.strip():
        return None

    scopes: List[str] = []
    for coin, pat in _COIN_PATTERNS.items():
        if pat.search(combined):
            scopes.append(coin)
    is_crypto_all = bool(_CRYPTO_ALL_RE.search(combined))
    is_macro = bool(_MACRO_RE.search(combined))
    if is_crypto_all:
        scopes.append("CRYPTO_ALL")
    if is_macro and (ev.get("category") in ("finance", "world") or score >= 7):
        scopes.append("MACRO_RISK")
    if not scopes:
        return None

    low = combined.lower()
    bull_hits = _count_term_hits(low, _BULL_TERMS)
    bear_hits = _count_term_hits(low, _BEAR_TERMS)
    if bull_hits == 0 and bear_hits == 0:
        return None

    polarity = (bull_hits - bear_hits) / float(bull_hits + bear_hits)
    score_w = ((max(score, 6) - 5.0) / 5.0) ** 1.5
    pub = int(ev.get("published_at") or 0)
    cre = int(ev.get("created_at") or 0)
    visible_ms = max(pub, cre) * 1000
    if visible_ms <= 0:
        return None

    return {
        "id": ev.get("id"),
        "source_name": ev.get("source_name") or "",
        "score": score,
        "title": title,
        "scopes": scopes,
        "polarity": polarity,
        "score_weight": score_w,
        "visible_ts_ms": visible_ms,
    }


def _scope_relevance(scopes: Sequence[str], target_coin: str, coin_only: bool = False) -> float:
    coin = target_coin.upper().replace("USDT", "")
    if coin in scopes:
        return 1.0
    if "CRYPTO_ALL" in scopes:
        return 0.85
    if (not coin_only) and "MACRO_RISK" in scopes:
        return 0.55
    return 0.0


def build_intel_news_timeline(
    bars: Sequence[Dict[str, Any]],
    target_symbol: str,
    raw_events: Sequence[Dict[str, Any]],
    half_life_hours: float = 12.0,
    coin_only: bool = False,
) -> List[Dict[str, Any]]:
    """Aggregate scored IntelHub events into strictly causal per-bar news features."""
    scored: List[Dict[str, Any]] = []
    for ev in raw_events:
        se = score_intel_event(ev)
        if se is None:
            continue
        rel = _scope_relevance(se["scopes"], target_symbol, coin_only=coin_only)
        if rel <= 0.0:
            continue
        copied = dict(se)
        copied["relevance"] = rel
        scored.append(copied)

    scored.sort(key=lambda r: int(r["visible_ts_ms"]))
    lam = math.log(2.0) / max(half_life_hours * 3600 * 1000.0, 1.0)
    cutoff_window_ms = int(half_life_hours * 4.0 * 3600 * 1000.0)

    out: List[Dict[str, Any]] = []
    active: List[Dict[str, Any]] = []
    ei = 0
    for b in bars:
        close_ms = int(b["close_time_ms"])
        while ei < len(scored) and int(scored[ei]["visible_ts_ms"]) <= close_ms:
            active.append(scored[ei])
            ei += 1
        min_ms = close_ms - cutoff_window_ms
        if active and int(active[0]["visible_ts_ms"]) < min_ms:
            active = [e for e in active if int(e["visible_ts_ms"]) >= min_ms]

        net_w = 0.0
        abs_w = 0.0
        shock = 0.0
        bull = 0.0
        top_title = ""
        top_impact = 0.0
        top_pol = 0.0
        top_score = 0
        for e in active:
            dt = max(0, close_ms - int(e["visible_ts_ms"]))
            decay = math.exp(-lam * dt)
            w = e["score_weight"] * e["relevance"] * decay
            signed = w * e["polarity"]
            net_w += signed
            abs_w += w
            if e["polarity"] < -0.15:
                shock += abs(signed)
            elif e["polarity"] > 0.15 and e["score"] >= 7:
                bull += signed
            if dt <= 12 * 3600 * 1000 and abs(signed) > top_impact:
                top_impact = abs(signed)
                top_title = e["title"]
                top_pol = e["polarity"]
                top_score = e["score"]

        sent = (net_w / (abs_w + 0.5)) if abs_w > 0 else 0.0
        out.append({
            "news_sentiment": _clamp(sent, -1.0, 1.0),
            "news_shock": shock,
            "news_bull": bull,
            "active_count": len(active),
            "top_headline": top_title,
            "top_polarity": round(top_pol, 2),
            "top_score": top_score,
        })
    return out


def align_crypto_cap_history_causal(
    bars: Sequence[Dict[str, Any]],
    target_symbol: str,
    cap_rows: Sequence[Dict[str, Any]],
    bucket_tz_offset_hours: int = 8,
) -> List[Dict[str, float] | None]:
    """Align hourly cap_crypto_history snapshots strictly after bucket closes (UTC).

    In IntelHub DB, bucket_time is formatted in CST (UTC+8), so we shift back to UTC
    and enforce visibility at max(bucket_utc + 1h, updated_at).
    """
    coin = target_symbol.upper().replace("USDT", "")
    parsed: List[Dict[str, Any]] = []
    for r in cap_rows:
        if (r.get("symbol") or "").upper() != coin:
            continue
        bt = str(r.get("bucket_time") or "").strip()
        if not bt:
            continue
        try:
            dt_local = datetime.strptime(bt[:16], "%Y-%m-%d %H:%M").replace(
                tzinfo=timezone(timedelta(hours=bucket_tz_offset_hours))
            )
            bucket_close_ms = int((dt_local.astimezone(timezone.utc).timestamp() + 3600.0) * 1000.0)
        except ValueError:
            continue
        upd_ms = int(r.get("updated_at") or 0) * 1000
        vis_ms = max(bucket_close_ms, upd_ms)
        parsed.append({
            "vis_ms": vis_ms,
            "oi": float(r.get("total_oi_usd") or 0.0),
            "funding_annual": float(r.get("okx_funding_annual") or 0.0),
            "taker_net_usd": float(r.get("okx_taker_net_usd") or 0.0),
        })
    parsed.sort(key=lambda x: x["vis_ms"])
    if not parsed:
        return [None] * len(bars)

    out: List[Dict[str, float] | None] = []
    pi = 0
    history: List[Dict[str, Any]] = []
    for b in bars:
        close_ms = int(b["close_time_ms"])
        while pi < len(parsed) and parsed[pi]["vis_ms"] <= close_ms:
            history.append(parsed[pi])
            pi += 1
        if not history:
            out.append(None)
            continue
        cur = history[-1]
        ref = history[max(0, len(history) - 7)]
        oi_chg = ((cur["oi"] / ref["oi"]) - 1.0) * 100.0 if ref["oi"] > 1e-6 else 0.0
        out.append({
            "oi_change_6h_pct": oi_chg,
            "okx_funding_annual": cur["funding_annual"],
            "okx_taker_net_usd": cur["taker_net_usd"],
        })
    return out


def _eval_v5_segment(
    bars: Sequence[Dict[str, Any]],
    news_timeline: Sequence[Dict[str, Any]],
    cap_timeline: Sequence[Dict[str, float] | None] | None,
    eval_start: int,
    eval_end: int,
    hmm: GaussianHMM3,
    scaler: StandardScaler,
    feats_4h: Sequence[List[float] | None],
    closed_4h_map: Sequence[int] | None,
    bars_4h: Sequence[Dict[str, Any]] | None,
    mode: str,
    timeframe: str = "4h",
    fee_bps: float = 10.0,
    temp: float = 2.0,
    shock_block: float = 1.20,
    shock_exit: float = 2.20,
    sent_floor: float = -0.22,
    bull_trigger: float = 0.80,
    tp1_atr: float = 1.05,
    tp2_atr: float = 2.20,
    tp1_frac: float = 0.65,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.32,
    risk_exit_thresh: float = 0.58,
    initial_equity: float = 1.0,
) -> Dict[str, Any]:
    closes = [float(b["close"]) for b in bars[:eval_end]]
    opens = [float(b["open"]) for b in bars[:eval_end]]
    lows = [float(b["low"]) for b in bars[:eval_end]]
    ema20 = _ema(closes, 20)
    ema21 = _ema(closes, 21)
    ema50 = _ema(closes, 50)
    ema100 = _ema(closes, 100)
    atrs = _atr(bars[:eval_end], 14)
    rsis = _rsi(closes, 14)
    flows = _flow_per_bar(bars[:eval_end])
    atrs_4h = _atr(bars_4h, 14) if bars_4h is not None else atrs

    fee = fee_bps / 10000.0
    is_mtf = timeframe == "30m" and closed_4h_map is not None
    max_hold = 120 if is_mtf else 18
    cooldown_bars = 8 if is_mtf else 2

    # Warm-start 4H Markov belief strictly on closed 4H bars before eval_start.
    last_4h = (closed_4h_map[eval_start - 1] if is_mtf else eval_start - 1) if eval_start > 0 else -1
    post_probs: List[float] | None = None
    next_pred: List[float] = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]
    if last_4h >= 12:
        for j in range(max(12, last_4h - 35), last_4h + 1):
            if feats_4h[j] is not None:
                post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(feats_4h[j]), temp=temp)

    equity = initial_equity
    eq_curve: List[float] = [equity]
    trade_rets: List[float] = []
    trades_log: List[Dict[str, Any]] = []
    blocked_cases: List[Dict[str, Any]] = []
    catalyst_cases: List[Dict[str, Any]] = []

    in_pos = False
    trade_base = equity
    qty_total = 0.0
    rem_frac = 0.0
    realized = 0.0
    s1_done = False
    entry_px = 0.0
    entry_idx = -1
    stop_px = 0.0
    tp1_px = 0.0
    tp2_px = 0.0
    peak_px = 0.0
    entry_tag = ""
    cooldown_until = -1

    pend: str | None = None
    p_size = 0.0
    p_stop = 0.0
    p_tp1 = 0.0
    p_tp2 = 0.0
    p_reason = ""
    p_tag = ""

    for i in range(eval_start, eval_end):
        fill = opens[i] if opens[i] > 0 else closes[i]
        if pend == "exit" and in_pos:
            part = qty_total * rem_frac * ((fill * (1.0 - fee) / entry_px) - 1.0)
            equity += trade_base * part
            tot = realized + part
            trade_rets.append(tot)
            trades_log.append({
                "entry_idx": entry_idx,
                "exit_idx": i,
                "tag": entry_tag,
                "ret_pct": round(tot * 100.0, 3),
                "reason": p_reason,
                "stage1_hit": s1_done,
            })
            if p_reason in ("stop", "risk_exit", "news_exit"):
                cooldown_until = i + cooldown_bars
            in_pos = False
            pend = None
        elif pend == "partial_tp" and in_pos and not s1_done:
            part = qty_total * tp1_frac * ((fill * (1.0 - fee) / entry_px) - 1.0)
            equity += trade_base * part
            realized += part
            rem_frac = max(0.0, 1.0 - tp1_frac)
            s1_done = True
            stop_px = max(stop_px, entry_px * (1.0 + 2.5 * fee))
            pend = None
        elif pend == "enter" and not in_pos:
            in_pos = True
            trade_base = equity
            qty_total = p_size
            rem_frac = 1.0
            realized = 0.0
            s1_done = False
            entry_px = fill * (1.0 + fee)
            entry_idx = i
            peak_px = fill
            stop_px = p_stop
            tp1_px = p_tp1
            tp2_px = p_tp2
            entry_tag = p_tag
            pend = None

        c4 = closed_4h_map[i] if is_mtf else i
        if c4 > last_4h:
            for j in range(max(last_4h + 1, 12), c4 + 1):
                if j < len(feats_4h) and feats_4h[j] is not None:
                    post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(feats_4h[j]), temp=temp)
            last_4h = c4

        c = closes[i]
        if in_pos:
            if c > peak_px:
                peak_px = c
            mtm = trade_base * qty_total * rem_frac * ((c * (1.0 - fee) / entry_px) - 1.0)
            eq_curve.append(equity + mtm)
        else:
            eq_curve.append(equity)

        if i >= eval_end - 1 or c4 < 14 or post_probs is None:
            continue

        cur_atr = max(atrs_4h[c4] if is_mtf else atrs[i], c * 0.004)
        news = news_timeline[i]
        cap = cap_timeline[i] if cap_timeline and i < len(cap_timeline) else None
        p_up = post_probs[STATE_TREND_UP]
        p_risk = post_probs[STATE_HIGH_RISK]
        p_risk_nxt = next_pred[STATE_HIGH_RISK]

        if in_pos:
            hit_stop = c <= stop_px
            hit_risk = p_risk >= risk_exit_thresh or p_risk_nxt >= risk_exit_thresh
            hit_news_exit = mode != "v4_tech_only" and news["news_shock"] >= shock_exit
            if hit_stop or hit_risk or hit_news_exit or (i - entry_idx) >= max_hold:
                pend = "exit"
                p_reason = "stop" if hit_stop else ("news_exit" if hit_news_exit else ("risk_exit" if hit_risk else "time_stop"))
            elif not s1_done and (c >= tp1_px or (entry_tag == "rev" and c >= ema21[i] and c > entry_px * (1.0 + 2.2 * fee))):
                pend = "partial_tp"
            elif s1_done and (c >= tp2_px or c <= peak_px * 0.975):
                pend = "exit"
                p_reason = "tp2" if c >= tp2_px else "runner_trail"
        elif i >= cooldown_until:
            prev_c = closes[i - 1]
            rev_sig = (
                p_risk < risk_entry_cap
                and p_risk_nxt < risk_entry_cap + 0.05
                and (rsis[i] < (34.0 if is_mtf else 38.0) or c < ema21[i] - 1.25 * (atrs[i] if is_mtf else cur_atr))
                and (c > opens[i] or c > prev_c)
                and flows[i] > (-0.02 if mode == "v5_sniper_strict" else -0.15)
                and c >= ema100[i] * 0.88
            )
            dip_sig = (
                mode != "v5_sniper_strict"
                and p_risk < risk_entry_cap
                and (ema20[i] > ema50[i] or p_up >= 0.45)
                and (lows[i] <= ema21[i] or rsis[i] < 48.0)
                and c > opens[i]
                and flows[i] >= -0.05
            )
            bull_cat_sig = (
                mode in ("v5_news_fusion", "v5_news_plus_capflow")
                and p_risk < risk_entry_cap
                and news["news_bull"] >= bull_trigger
                and news["news_sentiment"] >= 0.15
                and c > opens[i]
                and flows[i] > 0.0
            )
            tech_sig = rev_sig or dip_sig or bull_cat_sig
            if not tech_sig:
                continue

            tag = "rev" if rev_sig else ("catalyst" if bull_cat_sig else "dip")
            base_sz = _clamp(0.45 + 0.55 * (1.0 - p_risk) - 0.50 * p_risk, 0.35, 1.0)

            # News Panic Shield
            if mode != "v4_tech_only" and (news["news_shock"] >= shock_block or news["news_sentiment"] <= sent_floor):
                fwd_idx = min(eval_end - 1, i + (24 if is_mtf else 6))
                fwd_ret = (closes[fwd_idx] / max(c, 1e-12) - 1.0) * 100.0
                if len(blocked_cases) < 20:
                    blocked_cases.append({
                        "close_time_ms": int(bars[i]["close_time_ms"]),
                        "price": round(c, 2),
                        "fwd_24h_pct": round(fwd_ret, 2),
                        "news_shock": round(news["news_shock"], 2),
                        "news_sent": round(news["news_sentiment"], 2),
                        "headline": news["top_headline"],
                    })
                continue

            if mode == "v5_news_fusion" and tag == "dip" and news["news_sentiment"] < -0.05:
                continue
            if mode == "v5_news_plus_capflow" and cap is not None:
                # Reject longs if OKX taker net flow is strongly negative and funding is overheated.
                if cap["okx_taker_net_usd"] < -2_000_000 and cap["okx_funding_annual"] > 20.0:
                    continue

            if mode in ("v5_news_fusion", "v5_news_plus_capflow") and news["news_bull"] >= bull_trigger:
                base_sz = min(1.0, base_sz * 1.15)
                if len(catalyst_cases) < 10:
                    catalyst_cases.append({
                        "close_time_ms": int(bars[i]["close_time_ms"]),
                        "price": round(c, 2),
                        "news_bull": round(news["news_bull"], 2),
                        "headline": news["top_headline"],
                    })

            pend = "enter"
            p_size = base_sz
            p_tag = tag
            p_stop = c - stop_atr * cur_atr
            p_tp1 = c + tp1_atr * cur_atr
            p_tp2 = c + tp2_atr * cur_atr

    if in_pos:
        part = qty_total * rem_frac * ((closes[eval_end - 1] * (1.0 - fee) / entry_px) - 1.0)
        equity += trade_base * part
        tot = realized + part
        trade_rets.append(tot)
        trades_log.append({
            "entry_idx": entry_idx,
            "exit_idx": eval_end - 1,
            "tag": entry_tag,
            "ret_pct": round(tot * 100.0, 3),
            "reason": "segment_end",
            "stage1_hit": s1_done,
        })
        eq_curve[-1] = equity

    return {
        "equity_end": equity,
        "equity_curve": eq_curve,
        "trade_returns": trade_rets,
        "trades_log": trades_log,
        "blocked_cases": blocked_cases,
        "catalyst_cases": catalyst_cases,
    }


def run_v5_window_eval(
    bars: Sequence[Dict[str, Any]],
    target_symbol: str,
    raw_events: Sequence[Dict[str, Any]],
    eval_start_ms: int,
    mode: str = "v5_news_fusion",
    timeframe: str = "4h",
    cap_rows: Sequence[Dict[str, Any]] | None = None,
    fee_bps: float = 10.0,
) -> Dict[str, Any]:
    """Evaluate one mode strictly causally from eval_start_ms to end of `bars`."""
    is_mtf = timeframe == "30m"
    if is_mtf:
        bars_4h, closed_4h_map = resample_30m_to_4h_causal(bars)
        feats_4h = extract_asymmetric_4h_features(bars_4h)
        news_tl = build_intel_news_timeline(bars, target_symbol, raw_events, half_life_hours=6.0)
        cap_tl = align_crypto_cap_history_causal(bars, target_symbol, cap_rows or []) if cap_rows else None
        step = 720  # 15 days of 30m bars
        periods_per_year = 48.0 * 365.0
    else:
        bars_4h = list(bars)
        closed_4h_map = None
        feats_4h = extract_asymmetric_4h_features(bars_4h)
        news_tl = build_intel_news_timeline(bars, target_symbol, raw_events, half_life_hours=12.0)
        cap_tl = align_crypto_cap_history_causal(bars, target_symbol, cap_rows or []) if cap_rows else None
        step = 90  # 15 days of 4H bars
        periods_per_year = 6.0 * 365.0

    start_idx = next((i for i, b in enumerate(bars) if int(b["open_time_ms"]) >= eval_start_ms), 0)
    start_idx = max(start_idx, 120 if is_mtf else 60)
    n = len(bars)
    if start_idx >= n - 5:
        raise ValueError("insufficient bars after eval_start_ms")

    eq = 1.0
    agg_curve: List[float] = [eq]
    all_trades: List[float] = []
    all_logs: List[Dict[str, Any]] = []
    all_blocked: List[Dict[str, Any]] = []
    all_cat: List[Dict[str, Any]] = []
    oos_start_px = float(bars[start_idx]["open"] or bars[start_idx]["close"])
    oos_end_px = float(bars[-1]["close"])

    fs = start_idx
    while fs + 8 <= n:
        fe = min(n, fs + step)
        cutoff_ms = int(bars[fs - 1]["close_time_ms"])
        elig_idx = [j for j, b4 in enumerate(bars_4h) if int(b4["close_time_ms"]) <= cutoff_ms and feats_4h[j] is not None]
        train_idx = elig_idx[-360:]
        if len(train_idx) < 40:
            break
        train_rows = [feats_4h[j] for j in train_idx if feats_4h[j] is not None]
        scaler = StandardScaler.fit(train_rows)
        hmm = GaussianHMM3.fit(scaler.transform(train_rows), max_iter=30)

        seg = _eval_v5_segment(
            bars=bars,
            news_timeline=news_tl,
            cap_timeline=cap_tl,
            eval_start=fs,
            eval_end=fe,
            hmm=hmm,
            scaler=scaler,
            feats_4h=feats_4h,
            closed_4h_map=closed_4h_map,
            bars_4h=bars_4h,
            mode=mode,
            timeframe=timeframe,
            fee_bps=fee_bps,
            initial_equity=eq,
        )
        eq = seg["equity_end"]
        agg_curve.extend(seg["equity_curve"][1:])
        all_trades.extend(seg["trade_returns"])
        all_logs.extend(seg["trades_log"])
        all_blocked.extend(seg["blocked_cases"])
        all_cat.extend(seg["catalyst_cases"])
        fs = fe

    bh_pct = ((oos_end_px / max(oos_start_px, 1e-12)) - 1.0) * 100.0
    m = _compute_v3_metrics(agg_curve, all_trades, len(agg_curve) - 1, bh_pct, periods_per_year=periods_per_year)
    m["mode"] = mode
    m["timeframe"] = timeframe
    m["blocked_count"] = len(all_blocked)
    m["blocked_cases"] = all_blocked[:6]
    m["catalyst_cases"] = all_cat[:4]
    m["trades_log"] = all_logs
    return m


def _eval_v5_1y_segment(
    bars_4h: Sequence[Dict[str, Any]],
    feats_4h: Sequence[List[float] | None],
    fng_tl: Sequence[Dict[str, float] | None],
    news_tl: Sequence[Dict[str, Any]],
    eval_start: int,
    eval_end: int,
    hmm: GaussianHMM3,
    scaler: StandardScaler,
    mode: str,
    fee_bps: float = 10.0,
    temp: float = 2.0,
    tp1_atr: float = 1.05,
    tp2_atr: float = 2.20,
    tp1_frac: float = 0.65,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.32,
    risk_exit_thresh: float = 0.58,
    fng_greed_cap: float = 75.0,
    fng_drop_block: float = -18.0,
    coin_shock_block: float = 1.0,
    initial_equity: float = 1.0,
) -> Dict[str, Any]:
    closes = [float(b["close"]) for b in bars_4h[:eval_end]]
    opens = [float(b["open"]) for b in bars_4h[:eval_end]]
    lows = [float(b["low"]) for b in bars_4h[:eval_end]]
    ema20 = _ema(closes, 20)
    ema21 = _ema(closes, 21)
    ema50 = _ema(closes, 50)
    ema100 = _ema(closes, 100)
    atrs = _atr(bars_4h[:eval_end], 14)
    rsis = _rsi(closes, 14)
    flows = _flow_per_bar(bars_4h[:eval_end])
    fee = fee_bps / 10000.0
    max_hold = 18
    cooldown_bars = 2

    post_probs: List[float] | None = None
    next_pred: List[float] = [1.0 / 3.0, 1.0 / 3.0, 1.0 / 3.0]
    for j in range(max(12, eval_start - 36), eval_start):
        if feats_4h[j] is not None:
            post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(feats_4h[j]), temp=temp)

    equity = initial_equity
    eq_curve: List[float] = [equity]
    trade_rets: List[float] = []
    trades_log: List[Dict[str, Any]] = []
    blocked_news = 0
    blocked_fng = 0

    in_pos = False
    trade_base = equity
    qty_total = 0.0
    rem_frac = 0.0
    realized = 0.0
    s1_done = False
    entry_px = 0.0
    entry_idx = -1
    stop_px = 0.0
    tp1_px = 0.0
    tp2_px = 0.0
    peak_px = 0.0
    entry_tag = ""
    cooldown_until = -1

    pend: str | None = None
    p_size = 0.0
    p_stop = 0.0
    p_tp1 = 0.0
    p_tp2 = 0.0
    p_reason = ""
    p_tag = ""

    for i in range(eval_start, eval_end):
        fill = opens[i] if opens[i] > 0 else closes[i]
        if pend == "exit" and in_pos:
            part = qty_total * rem_frac * ((fill * (1.0 - fee) / entry_px) - 1.0)
            equity += trade_base * part
            tot = realized + part
            trade_rets.append(tot)
            trades_log.append({
                "entry_idx": entry_idx,
                "exit_idx": i,
                "tag": entry_tag,
                "ret_pct": round(tot * 100.0, 3),
                "reason": p_reason,
            })
            if p_reason in ("stop", "risk_exit"):
                cooldown_until = i + cooldown_bars
            in_pos = False
            pend = None
        elif pend == "partial_tp" and in_pos and not s1_done:
            part = qty_total * tp1_frac * ((fill * (1.0 - fee) / entry_px) - 1.0)
            equity += trade_base * part
            realized += part
            rem_frac = max(0.0, 1.0 - tp1_frac)
            s1_done = True
            stop_px = max(stop_px, entry_px * (1.0 + 2.5 * fee))
            pend = None
        elif pend == "enter" and not in_pos:
            in_pos = True
            trade_base = equity
            qty_total = p_size
            rem_frac = 1.0
            realized = 0.0
            s1_done = False
            entry_px = fill * (1.0 + fee)
            entry_idx = i
            peak_px = fill
            stop_px = p_stop
            tp1_px = p_tp1
            tp2_px = p_tp2
            entry_tag = p_tag
            pend = None

        if feats_4h[i] is not None:
            post_probs, next_pred = hmm.filter_step(post_probs, scaler.transform_one(feats_4h[i]), temp=temp)

        c = closes[i]
        if in_pos:
            if c > peak_px:
                peak_px = c
            mtm = trade_base * qty_total * rem_frac * ((c * (1.0 - fee) / entry_px) - 1.0)
            eq_curve.append(equity + mtm)
        else:
            eq_curve.append(equity)

        if i >= eval_end - 1 or i < 20 or post_probs is None:
            continue

        cur_atr = max(atrs[i], c * 0.004)
        p_up = post_probs[STATE_TREND_UP]
        p_risk = post_probs[STATE_HIGH_RISK]
        p_risk_nxt = next_pred[STATE_HIGH_RISK]
        fng = fng_tl[i]
        news = news_tl[i]

        if in_pos:
            hit_stop = c <= stop_px
            hit_risk = p_risk >= risk_exit_thresh or p_risk_nxt >= risk_exit_thresh
            if hit_stop or hit_risk or (i - entry_idx) >= max_hold:
                pend = "exit"
                p_reason = "stop" if hit_stop else ("risk_exit" if hit_risk else "time_stop")
            elif not s1_done and (c >= tp1_px or (entry_tag == "rev" and c >= ema21[i] and c > entry_px * (1.0 + 2.2 * fee))):
                pend = "partial_tp"
            elif s1_done and (c >= tp2_px or c <= peak_px * 0.975):
                pend = "exit"
                p_reason = "tp2" if c >= tp2_px else "runner_trail"
        elif i >= cooldown_until:
            prev_c = closes[i - 1]
            rev_sig = (
                p_risk < risk_entry_cap
                and p_risk_nxt < risk_entry_cap + 0.05
                and (rsis[i] < 38.0 or c < ema21[i] - 1.25 * cur_atr)
                and (c > opens[i] or c > prev_c)
                and flows[i] > -0.15
                and c >= ema100[i] * 0.88
            )
            dip_sig = (
                mode != "v5_sniper_fng"
                and p_risk < risk_entry_cap
                and (ema20[i] > ema50[i] or p_up >= 0.45)
                and (lows[i] <= ema21[i] or rsis[i] < 48.0)
                and c > opens[i]
                and flows[i] >= -0.05
            )
            if not (rev_sig or dip_sig):
                continue

            base_sz = _clamp(0.45 + 0.55 * (1.0 - p_risk) - 0.50 * p_risk, 0.35, 1.0)
            tag = "rev" if rev_sig else "dip"

            if mode in ("v5_fng_guard", "v5_fng_plus_coin_news", "v5_sniper_fng") and fng is not None:
                if fng["value"] >= fng_greed_cap or fng["chg_5d"] <= fng_drop_block:
                    blocked_fng += 1
                    continue
                if mode == "v5_sniper_fng" and fng["value"] > 38.0:
                    blocked_fng += 1
                    continue
                if fng["value"] <= 25.0 and p_risk < 0.25 and flows[i] > 0.0:
                    base_sz = min(1.0, base_sz * 1.15)

            if mode in ("v5_fng_plus_coin_news", "v5_sniper_fng") and news["news_shock"] >= coin_shock_block:
                blocked_news += 1
                continue

            pend = "enter"
            p_size = base_sz
            p_tag = tag
            p_stop = c - stop_atr * cur_atr
            p_tp1 = c + tp1_atr * cur_atr
            p_tp2 = c + tp2_atr * cur_atr

    if in_pos:
        part = qty_total * rem_frac * ((closes[eval_end - 1] * (1.0 - fee) / entry_px) - 1.0)
        equity += trade_base * part
        tot = realized + part
        trade_rets.append(tot)
        trades_log.append({
            "entry_idx": entry_idx,
            "exit_idx": eval_end - 1,
            "tag": entry_tag,
            "ret_pct": round(tot * 100.0, 3),
            "reason": "segment_end",
        })
        eq_curve[-1] = equity

    return {
        "equity_end": equity,
        "equity_curve": eq_curve,
        "trade_returns": trade_rets,
        "trades_log": trades_log,
        "blocked_fng": blocked_fng,
        "blocked_news": blocked_news,
    }


def run_v5_1y_eval(
    bars_4h: Sequence[Dict[str, Any]],
    target_symbol: str,
    fng_rows: Sequence[Dict[str, Any]],
    raw_events: Sequence[Dict[str, Any]],
    eval_start_ms: int,
    mode: str = "v5_fng_plus_coin_news",
    train_bars_4h: int = 360,
    test_bars_4h: int = 180,
    fee_bps: float = 10.0,
    tp1_atr: float = 1.05,
    stop_atr: float = 2.40,
    risk_entry_cap: float = 0.32,
    fng_greed_cap: float = 75.0,
    prefit_folds: Sequence[Tuple[int, int, StandardScaler, GaussianHMM3]] | None = None,
) -> Dict[str, Any]:
    """Causal 4H rolling evaluation with Fear & Greed + coin-specific news shield."""
    feats_4h = extract_asymmetric_4h_features(bars_4h)
    fng_tl = align_fng_to_bars_causal(list(bars_4h), list(fng_rows))
    news_tl = build_intel_news_timeline(bars_4h, target_symbol, raw_events, half_life_hours=12.0, coin_only=True)

    if prefit_folds is not None:
        fold_iter = [
            (fs, fe, sc, hm)
            for (fs, fe, sc, hm) in prefit_folds
            if fs >= 36 and fe <= len(bars_4h) and int(bars_4h[fe - 1]["close_time_ms"]) > eval_start_ms
        ]
    else:
        fold_iter = []
        start_idx = next((i for i, b in enumerate(bars_4h) if int(b["open_time_ms"]) >= eval_start_ms), train_bars_4h)
        fs = max(start_idx, train_bars_4h)
        while fs + 30 <= len(bars_4h):
            fe = min(len(bars_4h), fs + test_bars_4h)
            tr_start = max(12, fs - train_bars_4h)
            train_rows = [feats_4h[j] for j in range(tr_start, fs) if feats_4h[j] is not None]
            sc = StandardScaler.fit(train_rows)
            hm = GaussianHMM3.fit(sc.transform(train_rows), max_iter=30)
            fold_iter.append((fs, fe, sc, hm))
            fs = fe

    eq = 1.0
    agg_curve: List[float] = [eq]
    all_trades: List[float] = []
    all_logs: List[Dict[str, Any]] = []
    blk_fng = 0
    blk_news = 0
    oos_start_px = None
    oos_end_px = float(bars_4h[-1]["close"])

    for fs, fe, sc, hm in fold_iter:
        eff_start = max(fs, next((i for i, b in enumerate(bars_4h) if int(b["open_time_ms"]) >= eval_start_ms), fs))
        if eff_start >= fe - 1:
            continue
        if oos_start_px is None:
            oos_start_px = float(bars_4h[eff_start]["open"] or bars_4h[eff_start]["close"])
        oos_end_px = float(bars_4h[fe - 1]["close"])
        seg = _eval_v5_1y_segment(
            bars_4h=bars_4h,
            feats_4h=feats_4h,
            fng_tl=fng_tl,
            news_tl=news_tl,
            eval_start=eff_start,
            eval_end=fe,
            hmm=hm,
            scaler=sc,
            mode=mode,
            fee_bps=fee_bps,
            tp1_atr=tp1_atr,
            stop_atr=stop_atr,
            risk_entry_cap=risk_entry_cap,
            fng_greed_cap=fng_greed_cap,
            initial_equity=eq,
        )
        eq = seg["equity_end"]
        agg_curve.extend(seg["equity_curve"][1:])
        all_trades.extend(seg["trade_returns"])
        all_logs.extend(seg["trades_log"])
        blk_fng += seg["blocked_fng"]
        blk_news += seg["blocked_news"]

    bh_pct = ((oos_end_px / max(oos_start_px or 1.0, 1e-12)) - 1.0) * 100.0 if oos_start_px else 0.0
    m = _compute_v3_metrics(agg_curve, all_trades, len(agg_curve) - 1, bh_pct, periods_per_year=6.0 * 365.0)
    m["mode"] = mode
    m["blocked_fng"] = blk_fng
    m["blocked_news"] = blk_news
    m["trades_log"] = all_logs
    return m
