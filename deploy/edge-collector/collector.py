"""CN-Edge collector pushing raw unadjusted 1m bars to IntelHub with offline ring spool backfill."""

from __future__ import annotations

import json
import os
from typing import Any, Callable, Dict, List, Optional
from urllib import error, request

from providers import CNDataRouter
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
    ) -> None:
        self.router = router
        self.spool = spool
        self.push_fn = push_fn
        self.batch_size = max(1, batch_size)

    def collect_once(self, symbols: List[str]) -> Dict[str, int]:
        fetched = 0
        try:
            bars = self.router.fetch_bars(symbols)
            if bars:
                fetched = self.spool.push_many(bars)
        except Exception:
            # Keep flushing older spooled bars even if upstream provider temporarily fails.
            pass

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
            except Exception:
                failed = 1
                break

        return {
            "fetched": fetched,
            "flushed": flushed,
            "pending_spool": self.spool.size(),
            "push_failed": failed,
        }


def load_config_from_env() -> Dict[str, str]:  # pragma: no cover
    return {
        "hub_url": os.getenv("INTEL_HUB_URL", "http://127.0.0.1:45547"),
        "token": os.getenv("INTEL_HUB_API_TOKEN", ""),
        "spool_db": os.getenv("CN_EDGE_SPOOL_DB", os.path.expanduser("~/.hermes/intel/cn_edge_spool.db")),
    }
