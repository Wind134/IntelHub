"""Bounded SQLite ring spool for offline bar buffering and chronological backfill on reconnect."""

from __future__ import annotations

import json
import sqlite3
import threading
import time
from typing import Any, Dict, List, Tuple


class DiskRingSpool:
    """Stores pending 1m bars locally across CN-Edge network outages with bounded capacity."""

    def __init__(self, db_path: str, max_rows: int = 50000) -> None:
        self.db_path = db_path
        self.max_rows = max(100, max_rows)
        self._lock = threading.Lock()
        self._conn = sqlite3.connect(db_path, check_same_thread=False)
        self._conn.execute("PRAGMA journal_mode=WAL")
        self._conn.execute(
            """
            CREATE TABLE IF NOT EXISTS pending_bars (
                seq INTEGER PRIMARY KEY AUTOINCREMENT,
                symbol TEXT NOT NULL,
                close_time_ms INTEGER NOT NULL,
                payload_json TEXT NOT NULL,
                created_at INTEGER NOT NULL,
                UNIQUE(symbol, close_time_ms)
            )
            """
        )
        self._conn.commit()

    def close(self) -> None:
        with self._lock:
            self._conn.close()

    def push_many(self, bars: List[Dict[str, Any]]) -> int:
        if not bars:
            return 0
        now = int(time.time())
        with self._lock:
            cur = self._conn.cursor()
            inserted = 0
            for b in bars:
                cur.execute(
                    """
                    INSERT OR REPLACE INTO pending_bars(symbol, close_time_ms, payload_json, created_at)
                    VALUES(?, ?, ?, ?)
                    """,
                    (
                        str(b["symbol"]).upper(),
                        int(b["close_time_ms"]),
                        json.dumps(b, ensure_ascii=False),
                        now,
                    ),
                )
                inserted += 1
            # Enforce bounded ring size (drop oldest first)
            cur.execute("SELECT COUNT(*) FROM pending_bars")
            count = int(cur.fetchone()[0])
            if count > self.max_rows:
                overflow = count - self.max_rows
                cur.execute(
                    "DELETE FROM pending_bars WHERE seq IN (SELECT seq FROM pending_bars ORDER BY seq ASC LIMIT ?)",
                    (overflow,),
                )
            self._conn.commit()
            return inserted

    def peek_batch(self, limit: int = 200) -> List[Tuple[int, Dict[str, Any]]]:
        with self._lock:
            rows = self._conn.execute(
                "SELECT seq, payload_json FROM pending_bars ORDER BY close_time_ms ASC, seq ASC LIMIT ?",
                (limit,),
            ).fetchall()
        return [(int(seq), json.loads(raw)) for seq, raw in rows]

    def ack_seqs(self, seqs: List[int]) -> None:
        if not seqs:
            return
        with self._lock:
            placeholders = ",".join("?" for _ in seqs)
            self._conn.execute(f"DELETE FROM pending_bars WHERE seq IN ({placeholders})", seqs)
            self._conn.commit()

    def size(self) -> int:
        with self._lock:
            row = self._conn.execute("SELECT COUNT(*) FROM pending_bars").fetchone()
            return int(row[0]) if row else 0
