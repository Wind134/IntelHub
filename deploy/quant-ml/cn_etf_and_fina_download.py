"""Pure-stdlib Tushare Pro downloader for 6Y cross-asset ETF panel + A-share fina_indicator."""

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

ETF_UNIVERSE = (
    ("510300.SH", "沪深300ETF"),
    ("510500.SH", "中证500ETF"),
    ("159915.SZ", "创业板ETF"),
    ("588000.SH", "科创50ETF"),
    ("512890.SH", "红利低波ETF"),
    ("513100.SH", "纳指100ETF"),
    ("513500.SH", "标普500ETF"),
    ("513180.SH", "恒生科技ETF"),
    ("518880.SH", "黄金ETF"),
    ("511010.SH", "5年国债ETF"),
    ("511260.SH", "10年国债ETF"),
    ("511090.SH", "30年国债ETF"),
)

_LOCK = threading.Lock()
_LAST_TS = 0.0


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
                for entry in Path(f"/proc/{pid}/environ").read_bytes().split(b"\x00"):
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
    min_interval: float = 0.14,
    retries: int = 5,
) -> List[Dict[str, Any]]:
    global _LAST_TS
    body: Dict[str, Any] = {"api_name": api_name, "token": token, "params": params}
    if fields:
        body["fields"] = fields
    encoded = json.dumps(body).encode("utf-8")

    last_err = ""
    for attempt in range(retries):
        with _LOCK:
            now = time.monotonic()
            wait = min_interval - (now - _LAST_TS)
            if wait > 0:
                time.sleep(wait)
            _LAST_TS = time.monotonic()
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
            if "每分钟" in msg or "频率" in msg or code in (40203, -2002):
                time.sleep(5.0 + attempt * 3.0)
            else:
                time.sleep(1.0 + attempt * 1.5)
        except Exception as exc:
            last_err = str(exc)
            time.sleep(1.5 + attempt * 2.0)
    raise RuntimeError(f"tushare {api_name} failed for {params}: {last_err}")


def _fmt(v: Any) -> str:
    if v is None or v == "":
        return ""
    try:
        return f"{float(v):.6g}"
    except Exception:
        return ""


def download_etfs(token: str, out_dir: Path, start_date: str, end_date: str) -> None:
    out_dir.mkdir(parents=True, exist_ok=True)
    gz_path = out_dir / "etf_panel.csv.gz"
    total = 0
    with gzip.open(gz_path, "wt", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        w.writerow(["ts_code", "name", "trade_date", "open", "high", "low", "close", "vol", "amount", "adj_factor"])
        for code, name in ETF_UNIVERSE:
            daily = call_tushare(
                token,
                "fund_daily",
                {"ts_code": code, "start_date": start_date, "end_date": end_date},
                fields="ts_code,trade_date,open,high,low,close,vol,amount",
                min_interval=0.12,
            )
            adj = call_tushare(
                token,
                "fund_adj",
                {"ts_code": code, "start_date": start_date, "end_date": end_date},
                fields="ts_code,trade_date,adj_factor",
                min_interval=0.12,
            )
            adj_map = {str(r["trade_date"]): r.get("adj_factor") for r in adj}
            daily.sort(key=lambda r: str(r["trade_date"]))
            for r in daily:
                td = str(r["trade_date"])
                w.writerow(
                    [
                        code,
                        name,
                        td,
                        _fmt(r.get("open")),
                        _fmt(r.get("high")),
                        _fmt(r.get("low")),
                        _fmt(r.get("close")),
                        _fmt(r.get("vol")),
                        _fmt(r.get("amount")),
                        _fmt(adj_map.get(td, 1.0)),
                    ]
                )
            total += len(daily)
            print(f"[ETF] {code} {name}: {len(daily)} days", flush=True)
    print(f"DONE ETF: {gz_path} ({total} rows)", flush=True)


def fetch_one_fina(token: str, code: str, cache_dir: Path, start_date: str) -> int:
    fp = cache_dir / f"{code}.csv"
    if fp.exists() and fp.stat().st_size > 10:
        return 0
    rows = call_tushare(
        token,
        "fina_indicator",
        {"ts_code": code, "start_date": start_date},
        fields="ts_code,ann_date,end_date,roe,roe_dt,netprofit_yoy,or_yoy,grossprofit_margin,debt_to_assets",
        min_interval=0.18,
    )
    tmp = cache_dir / f"{code}.csv.tmp"
    with tmp.open("w", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        for r in rows:
            ann = str(r.get("ann_date") or "").strip()
            if len(ann) != 8:
                continue
            w.writerow(
                [
                    code,
                    ann,
                    str(r.get("end_date") or ""),
                    _fmt(r.get("roe")),
                    _fmt(r.get("roe_dt")),
                    _fmt(r.get("netprofit_yoy")),
                    _fmt(r.get("or_yoy")),
                    _fmt(r.get("grossprofit_margin")),
                    _fmt(r.get("debt_to_assets")),
                ]
            )
    tmp.replace(fp)
    return len(rows)


def download_fina(token: str, codes_file: Path, out_dir: Path, start_date: str, workers: int) -> None:
    codes = [ln.strip() for ln in codes_file.read_text(encoding="utf-8").splitlines() if ln.strip()]
    cache_dir = out_dir / "fina_per_code"
    cache_dir.mkdir(parents=True, exist_ok=True)
    t0 = time.time()
    print(f"Downloading fina_indicator for {len(codes)} stocks (workers={workers})...", flush=True)

    done = 0
    failed = 0
    with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as pool:
        futs = {pool.submit(fetch_one_fina, token, c, cache_dir, start_date): c for c in codes}
        for fut in concurrent.futures.as_completed(futs):
            code = futs[fut]
            try:
                fut.result()
            except Exception as exc:
                failed += 1
                if failed <= 5:
                    print(f"[WARN] fina {code}: {exc}", flush=True)
            done += 1
            if done % 200 == 0 or done == len(codes):
                print(f"FINA progress: {done}/{len(codes)} (failed={failed}, {time.time()-t0:.1f}s)", flush=True)

    gz_path = out_dir / "fina_indicator.csv.gz"
    total_rows = 0
    with gzip.open(gz_path, "wt", encoding="utf-8", newline="") as out_f:
        out_f.write("ts_code,ann_date,end_date,roe,roe_dt,netprofit_yoy,or_yoy,grossprofit_margin,debt_to_assets\n")
        for c in codes:
            fp = cache_dir / f"{c}.csv"
            if fp.exists():
                txt = fp.read_text(encoding="utf-8")
                if txt:
                    out_f.write(txt)
                    total_rows += txt.count("\n")
    print(f"DONE FINA: {gz_path} ({total_rows} rows, failed={failed}, {time.time()-t0:.1f}s)", flush=True)


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--etf-out-dir", default="/tmp/cn_etf_cache")
    parser.add_argument("--fina-out-dir", default="/tmp/cn_a_share_cache")
    parser.add_argument("--codes-file", default="/tmp/top800_codes.txt")
    parser.add_argument("--etf-start", default="20210101")
    parser.add_argument("--fina-start", default="20220101")
    parser.add_argument("--end-date", default="20261225")
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()

    token = resolve_tushare_token()
    if not token:
        print("ERROR: TUSHARE_TOKEN not found", file=sys.stderr)
        raise SystemExit(2)

    download_etfs(token, Path(args.etf_out_dir), args.etf_start, args.end_date)
    cf = Path(args.codes_file)
    if cf.exists():
        download_fina(token, cf, Path(args.fina_out_dir), args.fina_start, args.workers)
    else:
        print(f"WARN: codes file missing ({cf}), skipped fina_indicator", flush=True)


if __name__ == "__main__":
    main()
