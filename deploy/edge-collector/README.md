# deploy/edge-collector

Mainland CN-Edge collector designed for A-shares (`CN:600519.SH`, `CN:000001.SZ`):

- Primary feed via `AKShare` (MIT) with automatic exponential backoff on rate limits and failover to `BaoStock` (BSD).
- Bounded SQLite disk ring spool (`DiskRingSpool`) prevents data loss across cross-border network blips and flushes oldest closed 1m bars chronologically once `POST /api/v1/market/bars` becomes reachable.
- Strict raw unadjusted enforcement (`adjusted=False`) so Go `BarStore` and `quant-lab` DuckDB never mix pre-adjusted and raw bars.
