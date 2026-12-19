"""CN-Edge collector pushing raw unadjusted 1m bars to IntelHub with offline ring spool backfill."""

from __future__ import annotations

import json
import os
import re
import signal
import sys
import threading
import time
from typing import Any, Callable, Dict, List, Optional
from urllib import error, request

from providers import CNDataRouter, make_akshare_provider, make_baostock_provider, make_tushare_provider
from spool import DiskRingSpool


def default_http_pusher(hub_url: str, bearer_token: str, timeout: float = 8.0) -> Callable[[List[Dict[str, Any]]], int]:
    endpoint = hub_url.rstrip("/") + "/api/v1/market/bars"

    def _push(bars: List[Dict[str, Any]]) -> int:
        payload = json.dumps({"bars": bars}, ensure_ascii=False).encode("utf-8")
        req = request.Request(endpoint, data=payload, method="POST")
        req.add_header("Content-Type", "application/json")
        if bearer_token:
            req.add_header("Authorization", f"Bearer {bearer_token}")
        try:
            with request.urlopen(req, timeout=timeout) as resp:
                data = json.loads(resp.read().decode("utf-8"))
                return int(data.get("accepted", len(bars)))
        except error.HTTPError as exc:
            raise RuntimeError(f"hub rejected bars HTTP {exc.code}: {exc.read().decode('utf-8', 'ignore')}") from exc

    return _push


class EdgeCollector:
    """Orchestrates fetch -> disk spool -> chronological flush to Go Gateway /api/v1/market/bars."""

    def __init__(
        self,
        router: CNDataRouter,
        spool: DiskRingSpool,
        push_fn: Callable[[List[Dict[str, Any]]], int],
        batch_size: int = 200,
        log_fn: Optional[Callable[[str], None]] = None,
    ) -> None:
        self.router = router
        self.spool = spool
        self.push_fn = push_fn
        self.batch_size = max(1, batch_size)
        self.log_fn = log_fn or (lambda msg: sys.stderr.write(msg + "\n"))

    def collect_once(self, symbols: List[str]) -> Dict[str, Any]:
        fetched = 0
        fetch_error = ""
        try:
            bars = self.router.fetch_bars(symbols)
            if bars:
                fetched = self.spool.push_many(bars)
        except Exception as exc:
            fetch_error = str(exc)
            self.log_fn(f"[edge-collector] fetch failed: {fetch_error}")

        flushed = 0
        failed = 0
        while True:
            batch = self.spool.peek_batch(limit=self.batch_size)
            if not batch:
                break
            seqs = [seq for seq, _ in batch]
            payload = [b for _, b in batch]
            try:
                self.push_fn(payload)
                self.spool.ack_seqs(seqs)
                flushed += len(payload)
            except Exception as exc:
                self.log_fn(f"[edge-collector] push failed: {exc}")
                failed = 1
                break

        return {
            "fetched": fetched,
            "flushed": flushed,
            "pending_spool": self.spool.size(),
            "push_failed": failed,
            "fetch_error": fetch_error,
        }


def parse_symbols(raw: str) -> List[str]:
    """Splits comma/whitespace-separated symbol lists into uppercase tokens."""
    return [tok.upper() for tok in re.split(r"[\s,;]+", raw.strip()) if tok.strip()]


def load_config_from_env() -> Dict[str, str]:  # pragma: no cover
    return {
        "hub_url": os.getenv("INTEL_HUB_URL", "http://127.0.0.1:45547"),
        "token": os.getenv("INTEL_HUB_API_TOKEN", ""),
        "tushare_token": os.getenv("TUSHARE_TOKEN", ""),
        "region": os.getenv("INTEL_REGION", "cn").strip().lower() or "cn",
        "spool_db": os.getenv("CN_EDGE_SPOOL_DB", os.path.expanduser("~/.hermes/intel/cn_edge_spool.db")),
        "symbols": os.getenv("CN_EDGE_SYMBOLS", "CN:600519.SH,CN:300750.SZ,CN:510300.SH"),
        "interval_sec": os.getenv("CN_EDGE_INTERVAL_SEC", "60"),
        "batch_size": os.getenv("CN_EDGE_BATCH_SIZE", "200"),
    }


def run_loop(
    collector: EdgeCollector,
    symbols: List[str],
    interval_sec: float = 60.0,
    max_cycles: int = 0,
    sleep_fn: Optional[Callable[[float], None]] = None,
    stop_event: Optional[threading.Event] = None,
    log_fn: Optional[Callable[[str], None]] = None,
) -> int:
    """Runs periodic fetch + spool flush cycles until stop_event or max_cycles."""
    cycles = 0
    logger = log_fn or (lambda msg: sys.stderr.write(msg + "\n"))
    while True:
        if stop_event is not None and stop_event.is_set():
            break
        stats = collector.collect_once(symbols)
        cycles += 1
        logger(
            f"[edge-collector] cycle={cycles} fetched={stats['fetched']} "
            f"flushed={stats['flushed']} pending={stats['pending_spool']} failed={stats['push_failed']}"
        )
        if max_cycles > 0 and cycles >= max_cycles:
            break
        if stop_event is not None:
            if stop_event.wait(max(0.1, interval_sec)):
                break
        elif sleep_fn is not None:
            sleep_fn(max(0.1, interval_sec))
        else:  # pragma: no cover
            time.sleep(max(0.1, interval_sec))
    return cycles


def main() -> None:  # pragma: no cover
    cfg = load_config_from_env()
    symbols = parse_symbols(cfg["symbols"])
    interval_sec = max(5.0, float(cfg["interval_sec"]))
    batch_size = max(1, int(cfg["batch_size"]))

    if cfg["tushare_token"].strip():
        router = CNDataRouter(make_tushare_provider(cfg["tushare_token"]), make_akshare_provider())
    else:
        router = CNDataRouter(make_akshare_provider(), make_baostock_provider())
    spool = DiskRingSpool(cfg["spool_db"])
    pusher = default_http_pusher(cfg["hub_url"], cfg["token"])
    ec = EdgeCollector(router, spool, push_fn=pusher, batch_size=batch_size)

    stop_event = threading.Event()

    def _stop(*_args: Any) -> None:
        stop_event.set()

    signal.signal(signal.SIGINT, _stop)
    signal.signal(signal.SIGTERM, _stop)
    try:
        run_loop(ec, symbols, interval_sec=interval_sec, stop_event=stop_event)
    finally:
        spool.close()


if __name__ == "__main__":  # pragma: no cover
    main()
