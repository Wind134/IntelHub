"""Raw unadjusted OHLCV + corp_actions storage (DuckDB primary, SQLite fallback) with Data Gate."""

from __future__ import annotations

from dataclasses import dataclass
import sqlite3
from typing import Any, Dict, List, Optional

try:  # pragma: no cover - optional in lightweight CI envs
    import duckdb  # type: ignore
except ImportError:  # pragma: no cover
    duckdb = None


class DataGateError(RuntimeError):
    """Raised when required unadjusted bars, prior close, or corp_actions fail integrity checks."""


@dataclass
class CorpAction:
    symbol: str
    ex_time_ms: int
    split_ratio: float = 1.0  # e.g. 2.0 for 2-for-1 split
    cash_div: float = 0.0     # per-share cash dividend before ex-date
    source: str = ""


class ResearchStore:
    """Stores raw unadjusted bars and independent corp_actions with single-writer schema."""

    def __init__(self, db_path: str = ":memory:", prefer_duckdb: bool = True) -> None:
        self.db_path = db_path
        if prefer_duckdb and duckdb is not None:
            self.backend = "duckdb"
            self._conn = duckdb.connect(db_path)
        else:
            self.backend = "sqlite"
            self._conn = sqlite3.connect(db_path)
        self._migrate()

    def _migrate(self) -> None:
        stmts = [
            """
            CREATE TABLE IF NOT EXISTS raw_bars (
                symbol VARCHAR NOT NULL,
                timeframe VARCHAR NOT NULL,
                close_time_ms BIGINT NOT NULL,
                open DOUBLE NOT NULL,
                high DOUBLE NOT NULL,
                low DOUBLE NOT NULL,
                close DOUBLE NOT NULL,
                volume DOUBLE NOT NULL,
                adjusted BOOLEAN NOT NULL DEFAULT FALSE,
                source VARCHAR NOT NULL DEFAULT '',
                PRIMARY KEY (symbol, timeframe, close_time_ms)
            )
            """,
            """
            CREATE TABLE IF NOT EXISTS corp_actions (
                symbol VARCHAR NOT NULL,
                ex_time_ms BIGINT NOT NULL,
                split_ratio DOUBLE NOT NULL DEFAULT 1.0,
                cash_div DOUBLE NOT NULL DEFAULT 0.0,
                source VARCHAR NOT NULL DEFAULT '',
                PRIMARY KEY (symbol, ex_time_ms)
            )
            """,
        ]
        for sql in stmts:
            self._conn.execute(sql)
        if self.backend == "sqlite":
            self._conn.commit()

    def close(self) -> None:
        self._conn.close()

    def insert_raw_bars(self, bars: List[Dict[str, Any]]) -> int:
        inserted = 0
        for b in bars:
            if bool(b.get("adjusted", False)):
                raise DataGateError(f"refusing pre-adjusted bar for {b.get('symbol')}: raw OHLCV only")
            sql = (
                "INSERT OR REPLACE INTO raw_bars(symbol, timeframe, close_time_ms, open, high, low, close, volume, adjusted, source) "
                "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
            )
            self._conn.execute(
                sql,
                (
                    str(b["symbol"]).upper(),
                    str(b.get("timeframe", "1d")).lower(),
                    int(b["close_time_ms"]),
                    float(b["open"]),
                    float(b["high"]),
                    float(b["low"]),
                    float(b["close"]),
                    float(b["volume"]),
                    False,
                    str(b.get("source", "")),
                ),
            )
            inserted += 1
        if self.backend == "sqlite":
            self._conn.commit()
        return inserted

    def insert_corp_actions(self, actions: List[CorpAction]) -> int:
        inserted = 0
        for a in actions:
            sql = (
                "INSERT OR REPLACE INTO corp_actions(symbol, ex_time_ms, split_ratio, cash_div, source) "
                "VALUES (?, ?, ?, ?, ?)"
            )
            self._conn.execute(
                sql,
                (a.symbol.upper(), int(a.ex_time_ms), float(a.split_ratio), float(a.cash_div), a.source),
            )
            inserted += 1
        if self.backend == "sqlite":
            self._conn.commit()
        return inserted

    def load_bars(self, symbol: str, timeframe: str = "1d", max_close_ms: Optional[int] = None) -> List[Dict[str, Any]]:
        sym = symbol.upper()
        tf = timeframe.lower()
        if max_close_ms is not None:
            rows = self._conn.execute(
                "SELECT symbol, timeframe, close_time_ms, open, high, low, close, volume, adjusted, source "
                "FROM raw_bars WHERE symbol = ? AND timeframe = ? AND close_time_ms <= ? ORDER BY close_time_ms ASC",
                (sym, tf, int(max_close_ms)),
            ).fetchall()
        else:
            rows = self._conn.execute(
                "SELECT symbol, timeframe, close_time_ms, open, high, low, close, volume, adjusted, source "
                "FROM raw_bars WHERE symbol = ? AND timeframe = ? ORDER BY close_time_ms ASC",
                (sym, tf),
            ).fetchall()
        return [
            {
                "symbol": r[0],
                "timeframe": r[1],
                "close_time_ms": int(r[2]),
                "open": float(r[3]),
                "high": float(r[4]),
                "low": float(r[5]),
                "close": float(r[6]),
                "volume": float(r[7]),
                "adjusted": bool(r[8]),
                "source": r[9],
            }
            for r in rows
        ]

    def load_corp_actions(self, symbol: str) -> List[CorpAction]:
        rows = self._conn.execute(
            "SELECT symbol, ex_time_ms, split_ratio, cash_div, source FROM corp_actions WHERE symbol = ? ORDER BY ex_time_ms ASC",
            (symbol.upper(),),
        ).fetchall()
        return [
            CorpAction(symbol=r[0], ex_time_ms=int(r[1]), split_ratio=float(r[2]), cash_div=float(r[3]), source=r[4])
            for r in rows
        ]


def validate_data_gate(
    bars: List[Dict[str, Any]],
    corp_actions: Optional[List[CorpAction]] = None,
    require_corp_actions_for_equity: bool = True,
    max_gap_ms: Optional[int] = None,
) -> None:
    """Enforces strict pre-backtest / pre-open integrity checks; raises DataGateError on any gap or corruption."""
    if not bars:
        raise DataGateError("data gate failed: bar series is empty")
    if require_corp_actions_for_equity and corp_actions is None:
        raise DataGateError("data gate failed: corporate actions ledger is missing")

    prev_ts: Optional[int] = None
    prev_close: Optional[float] = None
    for b in bars:
        if bool(b.get("adjusted", False)):
            raise DataGateError(f"data gate failed: mixed pre-adjusted bar at {b.get('close_time_ms')}")
        ts = int(b["close_time_ms"])
        o, h, l, c = float(b["open"]), float(b["high"]), float(b["low"]), float(b["close"])
        if min(o, h, l, c) <= 0 or h < max(o, c) or l > min(o, c):
            raise DataGateError(f"data gate failed: invalid OHLC bounds at ts={ts}")
        if prev_ts is not None:
            if ts <= prev_ts:
                raise DataGateError(f"data gate failed: non-monotonic timestamps {prev_ts} -> {ts}")
            if max_gap_ms is not None and (ts - prev_ts) > max_gap_ms:
                raise DataGateError(f"data gate failed: gap {(ts - prev_ts)}ms > allowed {max_gap_ms}ms")
        if prev_close is not None and prev_close <= 0:
            raise DataGateError(f"data gate failed: missing prior close at ts={ts}")
        prev_ts = ts
        prev_close = c
