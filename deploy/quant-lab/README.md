# deploy/quant-lab

Offline research workstation module (runs on local dev box or CN high-memory node, NEVER on 2.4GB US VPS).

## Setup (Python 3.11 required for vectorbt)
```bash
uv venv --python 3.11 .venv
uv pip install -r requirements.txt
python -m unittest discover -s tests -v
```

## Core Guarantees
1. **Unadjusted Raw Bars + Point-in-Time (`pit_adjust.py`)**: Raw OHLCV bars and `corp_actions` live separately in DuckDB/SQLite; adjusting at `as_of_ms` ignores all future ex-dates to eliminate lookahead bias.
2. **Data Gate (`validate_data_gate`)**: Refuses backtests if prior closes, monotonic timestamps, or corporate action records are missing.
3. **Anti-Overfit Validation (`backtest.py`)**: Chronological Walk-Forward evaluation + ±15% Parameter-Plateau verification.
