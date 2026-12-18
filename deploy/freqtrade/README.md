# IntelHub Freqtrade Quant Sidecar

本目录提供与 IntelHub 资金看板配套的 **Freqtrade 量化 Sidecar** 部署模板与精选策略（默认强制 `--dry-run` 纸上模拟交易，绝不未经显式确认动用实盘资金）。

## 核心安全与风控约定
1. **Paper / Dry-Run 优先**：`config.example.json`、`docker-compose.yml` 与 `freqtrade.service` 均默认开启 `--dry-run`（模拟账户 `10,000 USDT`）。
2. **零提现权限 API Key**：若未来接入交易所实盘 API（如 OKX 或非美区节点的币安 `config.binance.example.json`），务必仅勾选「读取 + 现货/合约交易」，严禁勾选「提现」，绑定执行节点唯一静态 IP 白名单，且真实 `config.json` 已被 `.gitignore` 严格忽略，绝不入库。
3. **仅回环监听 (`127.0.0.1:8080`)**：Freqtrade Web/REST API 仅监听本机回环，由 IntelHub Go 服务端统一鉴权后代理控制，支持客户端一键触发 **Kill-Switch**（`/stopbuy` + `/forceexit all` + `/stop`）。（注：美国 IP 直连币安主站交易接口会触发 `HTTP 451` 封锁，币安通道必须部署在东京/新加坡/欧洲等非受限区节点。）
4. **策略来源**：
   - `MultiTimeframeTrendBreakout`（参考 GitHub `NostalgiaForInfinity` / 经典双均线突破）
   - `FundingRateMeanReversion`（参考 `freqtrade-strategies` 均值回归 + 资金费率过滤）
   - `IntelHubFirsthandSignal`（联动 IntelHub `/api/v1/capital/crypto/overview` OKX 主动净流入与 Hyperliquid OI 偏置）

## 快速回测与启动（Python venv 示例）
```bash
mkdir -p ~/freqtrade && cp -r deploy/freqtrade/* ~/freqtrade/
cd ~/freqtrade && cp config.example.json config.json
# 请先修改 config.json 中的 jwt_secret_key、ws_token 和 password
python3 -m venv .venv && source .venv/bin/activate
pip install freqtrade

# 下载近 90 天 OKX K 线并回测
freqtrade download-data --exchange okx --trading-mode futures --pairs BTC/USDT:USDT ETH/USDT:USDT SOL/USDT:USDT -t 15m 1h --days 90
freqtrade backtesting --config config.json --strategy MultiTimeframeTrendBreakout

# 在 ~/.hermes/intel/.env 中配置 Sidecar 连接信息后重启 intel-hub：
# QUANT_FREQTRADE_URL=http://127.0.0.1:8080
# QUANT_FREQTRADE_USER=intelhub_quant
# QUANT_FREQTRADE_PASS=<your_password>
```
