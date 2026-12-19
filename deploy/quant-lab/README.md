# deploy/quant-lab

Offline research workstation module (runs on local dev box or CN high-memory node, NEVER on 2.4GB US VPS).

## Setup (Python 3.11 required for vectorbt)
```bash
uv venv --python 3.11 .venv
uv pip install -r requirements.txt
python -m unittest discover -s tests -v
```

## Tushare Pro 一键下载与防泄漏回测（纯标准库，无需额外依赖）
```bash
export TUSHARE_TOKEN="your-tushare-token"
python tushare_fetch.py \
  --symbols CN:600519.SH,CN:300750.SZ,CN:510300.SH \
  --start 20240101 --end 20261219 \
  --db quant_research.db \
  --csv-dir ./exports \
  --run-backtest
```
- A 股自动支持 `daily` -> `fund_daily`（ETF）回退，并拉取 `adj_factor` 转换为独立 `corp_actions`。
- 导出 `*_raw_1d.csv`（原始未复权）与 `*_pit_qfq_1d.csv`（Point-in-Time 前复权），避免未来函数。
- 港美股支持 `hk_daily` / `us_daily`（若账户具备 `hk_daily_adj` 权限会自动提取复权因子）。

## Core Guarantees
1. **Unadjusted Raw Bars + Point-in-Time (`pit_adjust.py`)**: Raw OHLCV bars and `corp_actions` live separately in DuckDB/SQLite; adjusting at `as_of_ms` ignores all future ex-dates to eliminate lookahead bias.
2. **Data Gate (`validate_data_gate`)**: Refuses backtests if prior closes, monotonic timestamps, or corporate action records are missing.
3. **Anti-Overfit Validation (`backtest.py`)**: Chronological Walk-Forward evaluation + ±15% Parameter-Plateau verification.
