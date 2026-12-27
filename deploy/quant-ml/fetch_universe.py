"""Fetch & cache 3-year 4H candles from Binance Vision for a 12-coin major crypto universe."""

from __future__ import annotations

import argparse
import json
import time
import urllib.request
from pathlib import Path
from typing import Any, Dict, List

UNIVERSE_12 = (
    "BTCUSDT",
    "ETHUSDT",
    "SOLUSDT",
    "BNBUSDT",
    "XRPUSDT",
    "DOGEUSDT",
    "ADAUSDT",
    "AVAXUSDT",
    "LINKUSDT",
    "DOTUSDT",
    "LTCUSDT",
    "NEARUSDT",
)

BINANCE_VISION_URL = "https://data-api.binance.vision/api/v3/klines"


def fetch_4h_bars(symbol: str, target_bars: int = 6570) -> List[Dict[str, Any]]:
    """Paginate backwards on Binance Vision public klines (zero API key required)."""
    collected: Dict[int, Dict[str, Any]] = {}
    end_time_ms: int | None = None
    now_ms = int(time.time() * 1000)

    while len(collected) < target_bars:
        limit = min(1000, target_bars - len(collected) + 5)
        url = f"{BINANCE_VISION_URL}?symbol={symbol}&interval=4h&limit={limit}"
        if end_time_ms is not None:
            url += f"&endTime={end_time_ms}"
        req = urllib.request.Request(url, headers={"User-Agent": "IntelHub-QuantML/1.0"})
        with urllib.request.urlopen(req, timeout=20) as resp:
            rows = json.loads(resp.read().decode("utf-8"))
        if not rows:
            break

        oldest_open = None
        added = 0
        for row in rows:
            open_ms = int(row[0])
            close_ms = int(row[6])
            if close_ms > now_ms:
                continue
            if oldest_open is None or open_ms < oldest_open:
                oldest_open = open_ms
            if open_ms not in collected:
                collected[open_ms] = {
                    "open_time_ms": open_ms,
                    "close_time_ms": close_ms,
                    "open": float(row[1]),
                    "high": float(row[2]),
                    "low": float(row[3]),
                    "close": float(row[4]),
                    "volume": float(row[5]),
                    "quote_volume": float(row[7]),
                    "taker_buy_base_vol": float(row[9]),
                    "source": "binance_vision",
                }
                added += 1

        if oldest_open is None or added == 0 or len(rows) < 2:
            break
        end_time_ms = oldest_open - 1
        time.sleep(0.15)

    ordered = sorted(collected.values(), key=lambda b: b["open_time_ms"])
    if len(ordered) > target_bars:
        ordered = ordered[-target_bars:]
    return ordered


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--cache-dir", required=True)
    parser.add_argument("--target-bars", type=int, default=6570)
    args = parser.parse_args()

    out_dir = Path(args.cache_dir)
    out_dir.mkdir(parents=True, exist_ok=True)

    for sym in UNIVERSE_12:
        dest = out_dir / f"{sym}_4h_{args.target_bars}.json"
        if dest.exists():
            existing = json.loads(dest.read_text(encoding="utf-8"))
            print(f"[SKIP] {sym}: cached {len(existing)} bars")
            continue
        try:
            bars = fetch_4h_bars(sym, target_bars=args.target_bars)
            dest.write_text(json.dumps(bars, separators=(",", ":")), encoding="utf-8")
            print(f"[OK]   {sym}: fetched {len(bars)} bars -> {dest.name}")
        except Exception as exc:
            print(f"[WARN] {sym}: failed ({exc})")


if __name__ == "__main__":
    main()
