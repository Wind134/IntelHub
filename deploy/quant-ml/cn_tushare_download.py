"""Pure-stdlib Tushare Pro 3-year A-share cross-sectional panel downloader (zero token leakage)."""

from __future__ import annotations

import argparse
import concurrent.futures
import csv
import gzip
import json
import os
import re
import subprocess
import sys
import threading
import time
import urllib.request
from pathlib import Path
from typing import Any, Dict, List

ENDPOINT = "https://api.tushare.pro"

PANEL_COLS = [
    "trade_date",
    "ts_code",
    "open",
    "high",
    "low",
    "close",
    "pre_close",
    "pct_chg",
    "vol",
    "amount",
    "adj_factor",
    "turnover_rate_f",
    "volume_ratio",
    "pe_ttm",
    "pb",
    "ps_ttm",
    "circ_mv",
    "net_mf_amount",
    "elg_lg_net",
]

_RATE_LOCK = threading.Lock()
_LAST_CALL_TS = 0.0


def resolve_tushare_token() -> str:
    env_tok = os.environ.get("TUSHARE_TOKEN", "").strip()
    if env_tok:
        return env_tok
    cfg_path = Path.home() / ".hermes" / "intel" / "config.yaml"
    env_key = "TUSHARE_TOKEN"
    if cfg_path.exists():
        cfg = cfg_path.read_text(encoding="utf-8", errors="ignore")
        m = re.search(r"(?m)^\s*tushare_token:\s*(\S+)", cfg)
        if m:
            raw = m.group(1).strip("'\"")
            if raw and not raw.startswith("${"):
                return raw
            if raw.startswith("${") and raw.endswith("}"):
                env_key = raw[2:-1]
    for svc in ("intel-hub-edge.service", "intel-hub.service"):
        try:
            pid = subprocess.check_output(
                ["systemctl", "--user", "show", svc, "-p", "MainPID", "--value"],
                stderr=subprocess.DEVNULL,
            ).decode().strip()
            if pid and pid != "0" and os.path.exists(f"/proc/{pid}/environ"):
                raw_env = Path(f"/proc/{pid}/environ").read_bytes()
                for entry in raw_env.split(b"\x00"):
                    for k in (env_key, "TUSHARE_TOKEN", "INTEL_TUSHARE_TOKEN"):
                        prefix = (k + "=").encode()
                        if entry.startswith(prefix):
                            v = entry[len(prefix):].decode("utf-8", "ignore").strip()
                            if v:
                                return v
        except Exception:
            continue
    return ""


def call_tushare(
    token: str,
    api_name: str,
    params: Dict[str, Any],
    fields: str = "",
    min_interval: float = 0.08,
    retries: int = 5,
) -> List[Dict[str, Any]]:
    global _LAST_CALL_TS
    body: Dict[str, Any] = {"api_name": api_name, "token": token, "params": params}
    if fields:
        body["fields"] = fields
    encoded = json.dumps(body).encode("utf-8")

    last_err = ""
    for attempt in range(retries):
        with _RATE_LOCK:
            now = time.monotonic()
            wait = min_interval - (now - _LAST_CALL_TS)
            if wait > 0:
                time.sleep(wait)
            _LAST_CALL_TS = time.monotonic()

        try:
            req = urllib.request.Request(
                ENDPOINT,
                data=encoded,
                method="POST",
                headers={"Content-Type": "application/json"},
            )
            with urllib.request.urlopen(req, timeout=25) as resp:
                payload = json.loads(resp.read().decode("utf-8"))
            code = int(payload.get("code", -1) or 0)
            if code == 0:
                data = payload.get("data") or {}
                cols = [str(c) for c in (data.get("fields") or [])]
                items = data.get("items") or []
                return [dict(zip(cols, row)) for row in items]
            msg = str(payload.get("msg") or "")
            last_err = f"code={code} msg={msg}"
            # Back off longer on rate limit messages
            if "每分钟" in msg or "频率" in msg or code in (40203, -2002):
                time.sleep(3.5 + attempt * 2.5)
            else:
                time.sleep(1.0 + attempt * 1.5)
        except Exception as exc:
            last_err = str(exc)
            time.sleep(1.5 + attempt * 2.0)

    raise RuntimeError(f"tushare {api_name} failed for {params}: {last_err}")


def _num(v: Any) -> str:
    if v is None or v == "":
        return ""
    try:
        f = float(v)
        return f"{f:.6g}"
    except Exception:
        return ""


def _num_f(v: Any) -> float:
    if v is None or v == "":
        return 0.0
    try:
        return float(v)
    except Exception:
        return 0.0


def fetch_and_cache_day(token: str, td: str, day_dir: Path) -> int:
    out_file = day_dir / f"{td}.csv"
    if out_file.exists() and out_file.stat().st_size > 200:
        return 0

    daily = call_tushare(
        token,
        "daily",
        {"trade_date": td},
        fields="ts_code,open,high,low,close,pre_close,pct_chg,vol,amount",
    )
    if not daily:
        return 0
    adj = call_tushare(token, "adj_factor", {"trade_date": td}, fields="ts_code,adj_factor")
    basic = call_tushare(
        token,
        "daily_basic",
        {"trade_date": td},
        fields="ts_code,turnover_rate_f,volume_ratio,pe_ttm,pb,ps_ttm,circ_mv",
    )
    mf = call_tushare(
        token,
        "moneyflow",
        {"trade_date": td},
        fields="ts_code,buy_elg_amount,sell_elg_amount,buy_lg_amount,sell_lg_amount,net_mf_amount",
    )

    adj_map = {str(r["ts_code"]): r.get("adj_factor") for r in adj}
    basic_map = {str(r["ts_code"]): r for r in basic}
    mf_map = {str(r["ts_code"]): r for r in mf}

    tmp_file = day_dir / f"{td}.csv.tmp"
    with tmp_file.open("w", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        for r in daily:
            code = str(r["ts_code"])
            b = basic_map.get(code) or {}
            m = mf_map.get(code) or {}
            elg_lg_net = (
                _num_f(m.get("buy_elg_amount"))
                + _num_f(m.get("buy_lg_amount"))
                - _num_f(m.get("sell_elg_amount"))
                - _num_f(m.get("sell_lg_amount"))
            ) if m else ""
            w.writerow(
                [
                    td,
                    code,
                    _num(r.get("open")),
                    _num(r.get("high")),
                    _num(r.get("low")),
                    _num(r.get("close")),
                    _num(r.get("pre_close")),
                    _num(r.get("pct_chg")),
                    _num(r.get("vol")),
                    _num(r.get("amount")),
                    _num(adj_map.get(code)),
                    _num(b.get("turnover_rate_f")),
                    _num(b.get("volume_ratio")),
                    _num(b.get("pe_ttm")),
                    _num(b.get("pb")),
                    _num(b.get("ps_ttm")),
                    _num(b.get("circ_mv")),
                    _num(m.get("net_mf_amount")) if m else "",
                    f"{elg_lg_net:.6g}" if elg_lg_net != "" else "",
                ]
            )
    tmp_file.replace(out_file)
    return len(daily)


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--out-dir", default="/tmp/cn_a_share_cache")
    parser.add_argument("--start-date", default="20230901")
    parser.add_argument("--end-date", default="20261225")
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()

    token = resolve_tushare_token()
    if not token:
        print("ERROR: TUSHARE_TOKEN not found", file=sys.stderr)
        raise SystemExit(2)

    out_dir = Path(args.out_dir)
    day_dir = out_dir / "per_day_cache"
    day_dir.mkdir(parents=True, exist_ok=True)

    t0 = time.time()
    cal = call_tushare(
        token,
        "trade_cal",
        {"exchange": "SSE", "start_date": args.start_date, "end_date": args.end_date, "is_open": "1"},
        fields="cal_date",
    )
    dates = sorted({str(r["cal_date"]) for r in cal if r.get("cal_date")})
    print(f"Trading days to fetch: {len(dates)} ({dates[0]} -> {dates[-1]})", flush=True)

    # Stock basic (L + D + P to prevent survivorship bias)
    basic_all: List[Dict[str, Any]] = []
    for st in ("L", "D", "P"):
        rows = call_tushare(
            token,
            "stock_basic",
            {"list_status": st},
            fields="ts_code,name,industry,list_date,delist_date,list_status",
        )
        basic_all.extend(rows)
    (out_dir / "stock_basic.json").write_text(json.dumps(basic_all, ensure_ascii=False), encoding="utf-8")
    print(f"Saved stock_basic.json: {len(basic_all)} stocks", flush=True)

    for idx_code, fname in (("000300.SH", "index_000300.json"), ("000905.SH", "index_000905.json")):
        idx_rows = call_tushare(
            token,
            "index_daily",
            {"ts_code": idx_code, "start_date": args.start_date, "end_date": args.end_date},
            fields="trade_date,open,high,low,close,pre_close,pct_chg,vol,amount",
        )
        idx_rows.sort(key=lambda r: str(r["trade_date"]))
        (out_dir / fname).write_text(json.dumps(idx_rows), encoding="utf-8")
        print(f"Saved {fname}: {len(idx_rows)} days", flush=True)

    done = 0
    failed: List[str] = []
    with concurrent.futures.ThreadPoolExecutor(max_workers=args.workers) as pool:
        futs = {pool.submit(fetch_and_cache_day, token, td, day_dir): td for td in dates}
        for fut in concurrent.futures.as_completed(futs):
            td = futs[fut]
            try:
                fut.result()
                done += 1
                if done % 50 == 0 or done == len(dates):
                    elapsed = time.time() - t0
                    print(f"Progress: {done}/{len(dates)} days ({elapsed:.1f}s)", flush=True)
            except Exception as exc:
                failed.append(td)
                print(f"[WARN] {td}: {exc}", flush=True)

    if failed:
        print(f"FAILED days ({len(failed)}): {failed[:10]}", file=sys.stderr)

    # Merge into compact gzipped CSV
    gz_path = out_dir / "cn_daily_panel.csv.gz"
    total_rows = 0
    with gzip.open(gz_path, "wt", encoding="utf-8", newline="") as out_f:
        out_f.write(",".join(PANEL_COLS) + "\n")
        for td in dates:
            p = day_dir / f"{td}.csv"
            if not p.exists():
                continue
            txt = p.read_text(encoding="utf-8")
            if txt:
                out_f.write(txt)
                total_rows += txt.count("\n")

    size_mb = gz_path.stat().st_size / (1024 * 1024)
    print(f"DONE: {gz_path} ({size_mb:.2f} MB, {total_rows} rows, {time.time()-t0:.1f}s)", flush=True)


if __name__ == "__main__":
    main()
