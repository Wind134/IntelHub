# InformationPlatform 量化交易模块二轮修复与 K 线交互增强详细设计文档

- **日期**：2026-12-19
- **适用仓库**：`C:\Users\Ping\Desktop\Project\InformationPlatform`（`main` 分支）
- **定位**：基于第一轮 Phase 0–4 修复后的实机运行报错、功能核查与最新界面截图，汇总全部遗留 P0/P1 阻塞缺陷与 K 线专业交互升级方案，作为直接落地的开发与验收规格书。

---

## 一、总览：问题清单与优先级矩阵

| 编号 | 优先级 | 模块 | 问题 / 需求摘要 | 涉及核心文件 |
| :--- | :--- | :--- | :--- | :--- |
| **#1** | **P0** | Freqtrade 联动 | 启动报错 `cannot unmarshal number 3.0 into Go struct field .max_open_trades of type int`，导致拒绝启动且 Sidecar 状态退化为未连接 | `server/internal/quant/service.go` |
| **#2** | **P0** | 加密行情展示 | 概览显示 `CRYPTO FRESH`，但加密工作台无 K 线（`CRYPTO:SOLUSDT` 被错误规范化为 `CRYPTO:SOLUSDT/USDT`） | `server/internal/market/types.go`、`client/lib/widgets/quant_market_workspace_card.dart` |
| **#3** | **P0** | 持仓与平仓 UI | 模拟单已成交扣款，但前端未渲染 `openPositions` 持仓列表、无平仓入口、无近期委托/成交记录 | `client/lib/views/capital_quant_tab.dart`、`client/lib/widgets/quant_platform_cards.dart`、`server/internal/quant/gateway.go` |
| **#4** | **P1** | 富途行情与通道配置 | Go 后端从未调用 `broker-futu` 的 `/subscribe` 订阅港美股 K 线；「通道配置」缺少 OpenD 登录/权限状态反馈与一键订阅 | `server/internal/quant/adapter_http.go`、`server/internal/quant/feeder.go`、`client/lib/widgets/quant_connectors_dialog.dart` |
| **#5** | **P1** | K 线近 1 个月历史与拖拽缩放 | 现有 1m 内存环形队列仅存 ~5 天，日线/30m 样本极少；需分周期按需拉取近 1 个月历史，并支持鼠标左右拖动平移与滚轮缩放 | `server/internal/quant/feeder.go`、`server/internal/api/server.go`、`client/lib/core/api_client.dart`、`client/lib/widgets/quant_market_quote_card.dart` |
| **#6** | **P1** | K 线鼠标悬停查价（十字准星） | 当前 K 线为纯静态缩略图；需新增桌面端鼠标悬停 / 移动端长按十字准星、OHLCV+EMA9 实时价格信息栏与价格/时间坐标轴 | `client/lib/widgets/quant_market_quote_card.dart` |
| **#7** | **P2** | 概览卡片细节收口 | 「胜率 / 已平仓笔数」仍显示 `待接入`；「美股工作台」卡片直接显示共享账户 `HKD` 余额易混淆 | `server/internal/quant/gateway.go`、`client/lib/views/capital_quant_tab.dart` |

---

## 二、P0 阻塞缺陷详细修复方案

### 问题 #1：Freqtrade `show_config` 反序列化 `max_open_trades: 3.0` 失败

#### 1.1 现场报错与根因分析
- **前端报错**：
  - 点击「启动」：`操作失败：HttpException: 无法核验 Sidecar 运行配置，已拒绝启动: parse sidecar show_config: json: cannot unmarshal number 3.0 into Go struct field .max_open_trades of type int`
  - 状态提示：`已配置 Sidecar，当前未连接（parse sidecar show_config: ...）。请检查本机 127.0.0.1:8080 服务状态。`
- **根因定位**：
  - `server/internal/quant/service.go:383-395` 中 `fetchSidecarConfig` 将 `MaxOpenTrades` 定义为强类型 `int`：
    ```go
    var cfg struct {
        ...
        MaxOpenTrades int `json:"max_open_trades"`
    }
    ```
  - Freqtrade（Python）的 `GET /api/v1/show_config` 在部分配置或版本下会将 `max_open_trades` 序列化为浮点数（如 `3.0`），在无限制模式下还会返回 `-1`、`inf` 或字符串 `"unlimited"`。
  - Go 标准库 `encoding/json` 拒绝把带小数点的 JSON 数字 `3.0` 解析到 `int`，导致 `fetchSidecarConfig` 在以下两处同时失败：
    1. `service.go:757`（启动前置风控核验）直接拒绝启动；
    2. `service.go:477`（状态拉取）直接判为 Sidecar 不可用，导致界面虽然顶部绿灯 `ONLINE · Freqtrade`（仅 `/api/v1/ping` 成功），下方卡片却退回「信号雷达模式」。

#### 1.2 详细修复代码方案
1. **将 `MaxOpenTrades` 改为 `json.RawMessage` 并通过辅助函数兼容解析**（`server/internal/quant/service.go:383-420`）：
   ```go
   var cfg struct {
       State         string          `json:"state"`
       Strategy      string          `json:"strategy"`
       Timeframe     string          `json:"timeframe"`
       DryRun        *bool           `json:"dry_run"`
       MaxOpenTrades json.RawMessage `json:"max_open_trades"`
       StakeAmount   json.RawMessage `json:"stake_amount"`
       StakeCurrency string          `json:"stake_currency"`
       Exchange      string          `json:"exchange"`
   }
   ```
   新增解析函数 `parseFlexInt(raw json.RawMessage) (int, bool)`：
   - 忽略空值 / `null`；
   - 优先尝试 `float64` 解析：若 `math.IsNaN(f) || math.IsInf(f, 0)` 返回 `(-1, true)`（表示无限制）；否则返回 `(int(math.Round(f)), true)`；
   - 若为字符串：去除引号与空白，若为 `"unlimited"` / `"inf"` 返回 `(-1, true)`，否则尝试 `strconv.ParseFloat` 后 `int(math.Round(f))`。
2. **核验逻辑边界加固**（`server/internal/quant/service.go:438-440`）：
   - 当 `live.MaxOpenTrades == -1`（Freqtrade 设为无限制）而本地风控 `pol.MaxOpenTrades > 0` 时，应将其视为风控冲突并给出清晰提示（例如：`最大持仓数不一致：本地上限 %d，Sidecar 为无限制 (-1)`），而非因为 `live.MaxOpenTrades > 0` 条件跳过核验。

#### 1.3 回归测试用例（`server/internal/quant/service_test.go`）
- 新增用例覆盖 `show_config` 返回：
  - `"max_open_trades": 3.0` → 解析为 `3`，核验通过，不再报 unmarshal 错误；
  - `"max_open_trades": -1` → 解析为 `-1`，触发 `computePolicyMismatches` 告警；
  - `"max_open_trades": "unlimited"` → 正常解析为 `-1`，不报 JSON 错误；
  - `"max_open_trades": null` → 不报 JSON 错误。

---

### 问题 #2：加密工作台看不到行情（`CRYPTO:SOLUSDT` → `CRYPTO:SOLUSDT/USDT` 拼接 Bug）

#### 2.1 根因链路
实机截图中概览页显示 `加密工作台 FRESH`，证明后台 `BarFeeder` 已成功拉取 `CRYPTO:BTC/USDT`、`CRYPTO:ETH/USDT`、`CRYPTO:SOL/USDT`。但切入加密工作台后看不到行情的原因是前后端标的格式不兼容：
1. 前端预设写成了**无斜杠紧凑格式**：`client/lib/widgets/quant_market_workspace_card.dart:63`
   ```dart
   presets: ['CRYPTO:SOLUSDT', 'CRYPTO:BTCUSDT', 'CRYPTO:ETHUSDT'],
   ```
2. 后端 `server/internal/market/types.go:163-173` 的 `normalizeCrypto` 对所有不含 `/` 且长度在 `2..10` 的字符串无条件追加 `"/USDT"`：
   ```go
   func normalizeCrypto(body string) (string, Market, string, error) {
       base := strings.SplitN(body, ":", 2)[0]
       base = strings.ReplaceAll(base, "-", "/")
       if !strings.Contains(base, "/") && len(base) >= 2 && len(base) <= 10 {
           base += "/USDT"
       }
       ...
   }
   ```
3. 于是 `CRYPTO:SOLUSDT`（长度 7）被规范化成了 **`CRYPTO:SOLUSDT/USDT`**！
4. 前端调用 `GET /api/v1/market/bars?symbol=CRYPTO:SOLUSDT` 时：
   - 内存 `BarStore` 里存的是 `CRYPTO:SOL/USDT`，查 `CRYPTO:SOLUSDT/USDT` 命中 0 根；
   - 触发 `WarmSymbol("CRYPTO:SOLUSDT/USDT")` 兜底拉取：请求 OKX `instId=SOLUSDT-USDT` 返回错误，回退 Binance `symbol=SOLUSDTUSDT` 也返回 400；
   - 最终图表永远空白，共振扫描也是 `0/100`。

#### 2.2 详细修复方案
1. **后端 `normalizeCrypto` 智能拆解紧凑交易对**（`server/internal/market/types.go:163-173`）：
   ```go
   func normalizeCrypto(body string) (string, Market, string, error) {
       base := strings.SplitN(strings.ToUpper(strings.TrimSpace(body)), ":", 2)[0]
       base = strings.ReplaceAll(base, "-", "/")
       base = strings.ReplaceAll(base, "_", "/")
       if !strings.Contains(base, "/") {
           matched := false
           // 优先按常见计价币后缀拆分，避免将 SOLUSDT 拼成 SOLUSDT/USDT
           for _, quote := range []string{"USDT", "USDC", "FDUSD", "USD", "BTC", "ETH"} {
               if len(base) > len(quote)+1 && strings.HasSuffix(base, quote) {
                   base = strings.TrimSuffix(base, quote) + "/" + quote
                   matched = true
                   break
               }
           }
           if !matched && len(base) >= 2 && len(base) <= 10 {
               base += "/USDT"
           }
       }
       if !pairSlash.MatchString(base) {
           return "", "", "", fmt.Errorf("invalid CRYPTO symbol: %q", body)
       }
       return "CRYPTO:" + base, MarketCrypto, base, nil
   }
   ```
2. **前端预设同步统一为标准斜杠格式**（`client/lib/widgets/quant_market_workspace_card.dart:63`）：
   ```dart
   presets: ['CRYPTO:BTC/USDT', 'CRYPTO:ETH/USDT', 'CRYPTO:SOL/USDT'],
   defaultRefPrice: 95000.0, // 或在首次加载行情后自动用最新收盘价回填
   defaultStopLoss: 92000.0,
   ```
3. **自动回填参考价优化**：在单市场工作台选中某个标的（或首次加载该标的 K 线成功）时，若用户未手动修改过参考价，自动用 `bars.last.close` 回填「参考价」并以 `close * 0.98`（或共振接口的 `suggestedStopLoss`）回填「硬止损」，避免切换 BTC/SOL 时参考价仍停留在写死的旧价格。

#### 2.3 回归测试用例（`server/internal/market/market_test.go`）
- `CRYPTO:SOLUSDT` → `CRYPTO:SOL/USDT`
- `CRYPTO:BTCUSDT` → `CRYPTO:BTC/USDT`
- `CRYPTO:ETH-USDT` → `CRYPTO:ETH/USDT`
- `CRYPTO:SOL` → `CRYPTO:SOL/USDT`
- `BTC/USDT:USDT` → `CRYPTO:BTC/USDT`
- `CRYPTO:ETHBTC` → `CRYPTO:ETH/BTC`

---

### 问题 #3：下单后看不到持仓 & 缺少平仓与成交记录面板

#### 3.1 现状证据与代码缺口
- **截图证据**：在 `分账户多币种影子账本` 卡片中，`富途港美股共享盘 (futu_sim)` 显示总净值 `9998.80 HKD`、可用 `6995.80 HKD`（说明已有约 `3003 HKD` 的模拟持仓成交并扣款）；`OKX 加密模拟盘 (okx_paper)` 显示 `9990.01 USDT`。
- **代码缺口**：
  1. 后端 `server/internal/quant/gateway.go:81, 1061` 已经在 `GatewaySnapshot` 中返回 `open_positions`；
  2. 前端 `client/lib/core/quant_models.dart:568, 606` 已经解析了 `QuantPlatformSnapshot.openPositions`；
  3. **但整个 `client/lib/views/capital_quant_tab.dart` 和所有 Widget 文件对 `openPositions` 的引用次数为 0**；
  4. `client/lib/widgets/quant_market_workspace_card.dart:162` 仅写死了 `side: 'BUY'`，界面没有任何手动卖出/平仓入口；
  5. 前端也未展示近期已执行的委托/成交记录（用户点「审批并执行」后，待审批卡片变空，没有任何“已成交”去向反馈）。

#### 3.2 后端增强规格（`server/internal/quant/gateway.go`）
1. **为 `OpenPositions` 补充实时市值与浮动盈亏**：
   在 `GatewaySnapshot` 中可将 `OpenPositions` 升级为带实时估值的视图结构（保留原有 JSON 字段向下兼容）：
   ```go
   type PositionView struct {
       ledger.Position
       LastPrice        float64 `json:"last_price"`
       MarketValue      float64 `json:"market_value"`
       UnrealizedPnL    float64 `json:"unrealized_pnl"`
       UnrealizedPnLPct float64 `json:"unrealized_pnl_pct"`
   }
   ```
   - `LastPrice` 优先取 `g.bars.LatestBar(pos.Symbol).Close`，若暂无内存 Bar 则回退为 `pos.AvgCost`；
   - `MarketValue = pos.Qty * LastPrice`；
   - `UnrealizedPnL = (LastPrice - pos.AvgCost) * pos.Qty`；
   - `UnrealizedPnLPct = (LastPrice - pos.AvgCost) / pos.AvgCost * 100`。
2. **返回近期委托/成交历史 `recent_intents`（最近 20 条）**：
   - 在 `GatewaySnapshot` 新增 `RecentIntents []ledger.OrderIntent \`json:"recent_intents"\``（包含 `FILLED` / `PARTIAL_FILLED` / `SUBMITTED` / `REJECTED` / `CANCELED` 状态及成交均价/时间），让用户下单审批后立刻能看到订单去向。

#### 3.3 前端组件详细规格（`client/lib/widgets/quant_platform_cards.dart` & `capital_quant_tab.dart`）
1. **新增「当前模拟/实盘持仓」卡片（`QuantPositionsCard`）**：
   - **放置位置**：
     - 在「全部总览」视图：放在「待人工审批交易意图」紧下方、「分账户多币种影子账本」上方，展示全部市场持仓；
     - 在单市场工作台（A 股 / 港股 / 美股 / 加密）：过滤仅展示当前市场 `p.market == activeMarket` 的持仓，放在「标的行情走势」与「待人工审批」之间。
   - **每行展示字段**：
     - 标的（点击可联动切换上方 K 线图到该标的）+ 市场徽章 + 账户标签（如 `futu_sim`）；
     - 持仓数量 `qty`、成本均价 `avgCost`、现价 `lastPrice`、市值 `marketValue`；
     - 浮动盈亏金额与百分比（红绿着色）+ 当前硬止损价 `stopLoss`；
     - **操作按钮「发起平仓」**：点击后调用 `onProposeIntent(accountId: p.accountId, symbol: p.symbol, side: 'SELL', refPrice: p.lastPrice > 0 ? p.lastPrice : p.avgCost, stopLoss: 0, rationale: '手动平仓提案')`，或弹出简洁确认框允许微调卖出价/数量，提交后在待审批列表或直接按现有审批流执行。
2. **新增「近期委托与成交记录」折叠/列表卡片（`QuantRecentOrdersCard`）**：
   - 展示最近 10–20 条非 `PENDING` 状态的意图记录：时间、标的、方向（`BUY`/`SELL`）、数量、限价/成交价、状态徽章（`FILLED 已成交` / `SUBMITTED 已提交` / `REJECTED 已驳回` / `CANCELED 已撤单`）及驳回原因。
3. **审批成功即时反馈**：
   - 在 `capital_quant_tab.dart` 点击「审批并执行」成功后，弹出 SnackBar 明确提示：`已提交并成交/入账：{symbol} {side} {qty} 股/张`，并立即刷新 `snapshot` 以更新持仓卡片和账户余额。

---

## 三、P1 通道与行情完整性修复方案

### 问题 #4：美股/港股行情接入富途 OpenD API 与「通道配置」登录体验补齐

#### 4.1 现状诊断
1. **为什么感觉美股没接富途 API**：
   - `server/internal/quant/feeder.go:725-808` 的 `FetchStockBars` 对港股/美股目前**只请求 Yahoo Finance**；
   - 虽然 `deploy/broker-futu/app.py:149-163` 和 `futu_client.py:254` 已经实现了 `POST /subscribe` 与 K 线回推到 `/api/v1/market/bars`，但 **Go 后端全库搜索 `/subscribe` 为 0 次调用**，导致富途侧车根本不知道要订阅哪些港美股标的。
2. **关于「没有各平台登录窗口」**：
   - 顶部工具栏已具备「通道配置」按钮（`client/lib/widgets/quant_connectors_dialog.dart`），支持富途 OpenD、Freqtrade 加密、A 股 Edge/QMT 三通道热配置。
   - **安全边界需在界面明示**：富途账号登录、手机/图形验证码和实盘交易解锁按富途官方协议必须在用户本机/备机的 **FutuOpenD 网关程序** 中完成，本软件不采集也不保存券商登录密码与交易密码。
   - 但当前弹窗缺少 OpenD 运行状态细项（是否已登录、是否卡在验证码、港美股行情权限是否到位）和「一键同步订阅」按钮，导致用户无从判断 OpenD 是否已接通。

#### 4.2 后端改造详细清单
1. **`server/internal/quant/adapter_http.go` 新增侧车健康与订阅方法**：
   ```go
   type FutuHealthStatus struct {
       OK           bool `json:"ok"`
       TrdEnv       struct {
           Enabled         bool   `json:"enabled"`
           TrdEnv          string `json:"trd_env"`
           OpenDConnected  bool   `json:"opend_connected"`
           CaptchaRequired bool   `json:"captcha_required"`
           LV1HK           bool   `json:"lv1_hk"`
           LV1US           bool   `json:"lv1_us"`
       } `json:"trd_env"`
       Quota struct {
           Used int `json:"used"`
           Max  int `json:"max"`
       } `json:"quota"`
   }

   func (a *HTTPBrokerAdapter) FetchHealth(ctx context.Context) (*FutuHealthStatus, error)
   func (a *HTTPBrokerAdapter) Subscribe(ctx context.Context, symbols []string, pinned bool) error
   ```
2. **自动触发富途港美股订阅**（`server/internal/quant/connectors.go` & `feeder.go`）：
   - 当富途通道保存启用（热重载）或服务启动检测到富途通道在线时，提取 `BarFeeder.activeSymbols(ctx)` 中所有 `HK:` 与 `US:` 标的，自动调用 `futuAdapter.Subscribe(ctx, hkUsSymbols, false)`；
   - 当用户在前端切换查看某只未订阅的港股/美股标的时（`handleQueryMarketBars`），若富途适配器在线且该标的近 2 分钟内无 `source=futu` 的新鲜 Bar，异步触发一次 `futuAdapter.Subscribe(ctx, []string{canon}, false)`；
   - **美股行情权限兜底策略**：若用户富途账户仅开通港股 LV1 而未购买美股实时 LV1 付费包（`lv1_us=false`），`broker-futu` 需真实回报 `lv1_us=false`（修复 `futu_client.py` 中硬编码 `lv1_us=True` 的问题），Go 端自动无缝回退 Yahoo Finance 提供美股 1m/30m/日线行情，并在 UI 清晰标注 `源: yahoo_1m`（而非报错或黑屏）。
3. **新增手工同步订阅 API**：
   - `POST /api/v1/quant/connectors/futu/sync-subscriptions`：供前端「通道配置」弹窗点击「立即同步港美股订阅」后返回 `{ "subscribed": [...], "quota_used": N, "quota_max": 300 }`。

#### 4.3 前端「通道配置」弹窗增强（`client/lib/widgets/quant_connectors_dialog.dart`）
- 在「富途 OpenD」Tab 顶部增加醒目的**前置接入指引提示条**：
  > 接入步骤：① 在本机或备机启动并登录 **FutuOpenD**（完成手机/图形验证码，默认监听 `127.0.0.1:11111`）→ ② 启动 `deploy/broker-futu` 侧车（默认 `127.0.0.1:18820`）→ ③ 在下方填入侧车地址与 Bearer Token 并点击「测试连接」。
- 测试连接与加载状态时，增加 4 个细粒度状态徽章：
  - `OpenD 网关：已连通 / 未连通`
  - `登录验证：正常 / 需在 OpenD 完成验证码`
  - `港股行情权限：已就绪 / 降级 Yahoo`
  - `美股行情权限：已就绪 / 降级 Yahoo`
- 在底部操作区增加「同步港美股订阅」按钮（仅富途在线时可用），并实时更新 `富途订阅额度水位：used / 300`。

---

## 四、K 线图表升级详细设计（近 1 个月历史 + 拖拽缩放 + 悬停查价）

### 功能 #5：近 1 个月行情展示 & 鼠标左右拖动/缩放

#### 5.1 架构原则：为什么不能靠扩大 1m 内存环形队列解决
- 当前 `server/internal/market/ringbuf.go:11` 的 `DefaultRingCapacity = 2400`，在股票市场仅覆盖约 5 个交易日（截图中 `5m/30m/1d 样本: 250/50/5`），在 7×24 加密市场仅覆盖 1.67 天。
- 若强行在内存存 1 个月的 1m K 线：
  - 加密单标的 1 个月 = `30 * 24 * 60 = 43,200` 根，60 只标的即 260 万根；
  - 免费 1m 接口本身不支持 1 个月跨度（Yahoo `1m` 上限 7 天，腾讯 `m1` 单次最多约 240–320 根）。
- **正确架构**：**交易引擎的 1m `BarStore` 维持 `2400` 根不变**；看图用的长周期历史数据采用 **按周期按需直拉 + 独立图表缓存（Chart History Cache）+ 尾部实时 Bar 拼接**。

#### 5.2 各市场 × 各周期数据源与跨度规划

| 周期 | 目标展示跨度 | 约含 K 线根数 | A 股数据源 | 港股 / 美股数据源 | 加密货币数据源 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`1m`** | 近 1–5 交易日（加密近 1–2 天） | 240 – 1,500 | 现有内存 `BarStore`（腾讯/Tushare/Edge） | 现有内存 `BarStore`（富途/Yahoo） | 现有内存 `BarStore`（OKX/Binance） |
| **`5m`** | 近 10–15 天 | 480 – 1,000 | 腾讯 `mkline?param=sh600519,m5,,320`（约 7 交易日）或 Tushare `stk_mins(5min)`；Yahoo `interval=5m&range=1mo` 兜底 | Yahoo `interval=5m&range=1mo`（单次返回近 1 个月 5m）；富途历史 K 线可选 | Binance Vision `interval=5m&limit=1000`（单次覆盖 ~3.5 天，可翻页 2–3 次）或 OKX `bar=5m` |
| **`30m`** | **近 1 个月（核心看盘周期）** | 股票 ~160–280 根；加密 ~1,440 根 | 腾讯 `mkline?param=sh600519,m30,,320`（单次 320 根 ≈ **40 交易日 > 1 个月**）；Yahoo `interval=30m&range=1mo` 兜底 | Yahoo `interval=30m&range=1mo`（单次完整覆盖 1 个月） | Binance Vision `interval=30m&limit=1000`（单次 20.8 天，按 `endTime` 翻页 1 次即满 30 天）；OKX `bar=30m` 兜底 |
| **`1d`（日线）** | **近 3 个月（含近 1 个月完整视图）** | 股票 ~60 根；加密 ~90 根 | 腾讯 `kline?param=sh600519,day,,,90,qfq` 或不复权日线；Yahoo `interval=1d&range=3mo` | Yahoo `interval=1d&range=3mo` | OKX `bar=1D&limit=90` / Binance Vision `interval=1d&limit=90` |

> **注**：为保持与系统风控口令一致，图表历史拉取默认与现有不复权（unadjusted）价格体系对齐，避免日线前复权价与内存 1m 实时价在拼接处出现断层跳空。

#### 5.3 后端详细改动清单
1. **扩展 `GET /api/v1/market/bars` 接口**（`server/internal/api/server.go:1895-1936`）：
   - 保留现有参数 `symbol`、`timeframe`（`1m`/`5m`/`30m`/`1d`）、`limit`；
   - 提高默认/上限 `limit`：当 `timeframe` 为 `30m` 或 `1d` 时默认 `limit=500`（上限 `2000`），前端 `api_client.dart:970` 默认改为 `limit: 500`（不再写死 80 根！）；
   - 新增逻辑：
     - 当 `timeframe == "1m"`：沿用现有 `s.quantGw.Bars().Synthesize(symbol, "1m")`；
     - 当 `timeframe` 为 `5m` / `30m` / `1d`：调用新增的 `s.barFeeder.GetChartBars(ctx, symbol, timeframe, limit)`：
       1. 先查 `BarFeeder` 内部独立的只读缓存 `chartCache[canon+"|"+tf]`（TTL：`5m` 缓存 2 分钟、`30m` 缓存 5 分钟、`1d` 缓存 15 分钟）；
       2. 缓存未命中或过期时，按上表对应周期源拉取近 1 个月（日线近 3 个月）历史 Bar；
       3. 从 `s.quantGw.Bars().Synthesize(symbol, timeframe)` 取出最新实时合成 Bar，按 `CloseTimeMS`（或同周期桶时间对齐）与历史 Bar **去重合并**，保证右侧最后一根 K 线永远与实时行情同步；
       4. 若上游历史拉取失败，优雅降级返回内存合成结果，不报错。
2. **补充共振分析样本质量（可选加分）**：
   - `AnalyzeResonance` 在计算日线趋势时，若内存中 1m 合成的日线不足 20 根，可复用 `chartCache` 中的 `1d` 历史 Bar，解决截图中 `日线样本仅 5 根` 导致趋势指标不稳的问题。

#### 5.4 前端视口平移与缩放详细规格（`client/lib/widgets/quant_market_quote_card.dart`）
将 `SymbolMarketQuoteCard` 从 `StatelessWidget` 重构为 `StatefulWidget`，新增视口状态管理：

1. **核心状态变量**：
   ```dart
   int _visibleCount = 60;      // 当前视口展示的 K 线根数，范围 [20, 180]
   int _endIndex = 0;           // 当前视口最右侧 K 线在 widget.bars 中的索引
   bool _followLatest = true;   // 是否自动贴齐最新 K 线（用户向左拖动后自动置 false）
   double _dragAccumPx = 0.0;   // 水平拖拽像素累加器，防止微小移动丢失手感
   ```
   - 当 `didUpdateWidget` 收到新 `bars` 时：
     - 若切换了 `symbol` 或 `timeframe`：重置 `_followLatest = true`、`_visibleCount = 60`、`_endIndex = bars.length - 1`、清空悬停状态；
     - 若同标的定时刷新且 `_followLatest == true`：自动将 `_endIndex` 推进到 `bars.length - 1`；
     - 若 `_followLatest == false`（用户正在看历史）：保持用户当前视口不跳动（按时间戳锚定或保持 `_endIndex` 不变）。
2. **交互手势实现**：
   - **鼠标左键左右拖动平移**（桌面 & 移动端通用）：
     - 包裹 `GestureDetector(onHorizontalDragStart, onHorizontalDragUpdate, onHorizontalDragEnd)`；
     - 在 `onHorizontalDragUpdate(details)` 中累加 `_dragAccumPx += details.delta.dx`；
     - 计算单根 K 线步宽 `stepPx = chartWidth / _visibleCount`；
     - 当 `|_dragAccumPx| >= stepPx` 时，计算偏移根数 `shiftBars = (_dragAccumPx / stepPx).truncate()`：
       - 向右拖（`dx > 0`）表示拉出更早的历史 → `_endIndex -= shiftBars`；
       - 向左拖（`dx < 0`）表示滑向最新行情 → `_endIndex -= shiftBars`；
       - 严格限制 `_endIndex` 在 `[min(bars.length - 1, _visibleCount - 1), bars.length - 1]` 之间；
       - 若 `_endIndex == bars.length - 1` 自动恢复 `_followLatest = true`，否则置为 `false`；
       - `_dragAccumPx -= shiftBars * stepPx`。
   - **鼠标滚轮缩放 K 线疏密**（桌面端）：
     - 外层包裹 `Listener(onPointerSignal: (event) { ... })`；
     - 当 `event is PointerScrollEvent` 时：
       - 向上滚（`scrollDelta.dy < 0`）放大（减少 `_visibleCount`，每次约 10%–15%，下限 20 根）；
       - 向下滚（`scrollDelta.dy > 0`）缩小（增加 `_visibleCount`，上限 180 根或 `bars.length`）；
       - 保持鼠标光标所在比例位置的 K 线尽量锚定不动。
   - **「回到最新」快捷按钮**：
     - 当 `!_followLatest && _endIndex < bars.length - 1` 时，在图表右下角叠加一个小胶囊按钮 `回到最新 ⏭`，点击即重置 `_followLatest = true` 并跳转回最新 K 线。
3. **EMA9 计算防跳变细节**：
   - **必须先在全量 `widget.bars` 上计算好 `List<double> ema9List`**，再按 `[startIndex, endIndex]` 同步切片传入 `_MiniCandleChartPainter`；切忌只拿可见视口重算 EMA9，否则左右拖动时均线左端会不断抖动失真。
4. **纵轴自适应**：
   - `minP`、`maxP`、`maxV` 严格只按当前视口切片 `visibleBars` 计算，上下各留 6% padding，确保拖到任意历史区间时 K 线都铺满且清晰。

---

### 功能 #6：K 线鼠标悬停（及移动端长按）展示价格信息

#### 6.1 交互与命中计算
- **状态变量**：
  ```dart
  int? _hoveredVisibleIdx; // 当前悬停在 visibleBars 中的索引（null 表示未悬停）
  Offset? _hoverPos;       // 光标在图表绘制区内的局部坐标
  ```
- **桌面端悬停**：
  - 使用 `MouseRegion(cursor: _dragging ? SystemMouseCursors.grabbing : SystemMouseCursors.precise, onHover: ..., onExit: ...)`；
  - 鼠标在图表绘制区域内移动时：
    - 扣除右侧价格轴宽度 `rightAxisW`（约 `56.0`）与底部时间轴高度 `bottomAxisH`（约 `18.0`），得到有效绘图宽 `plotW`；
    - 计算命中索引：`idx = ((localX / plotW) * visibleBars.length).floor().clamp(0, visibleBars.length - 1)`；
    - 仅当 `idx != _hoveredVisibleIdx` 或 Y 坐标变化超过 1px 时调用 `setState`，保证 60fps 流畅度。
  - `onExit` 时清空 `_hoveredVisibleIdx = null; _hoverPos = null`。
- **移动端适配（Android）**：
  - 增加 `onLongPressStart` / `onLongPressMoveUpdate` / `onLongPressEnd` 驱动同一套 `_hoveredVisibleIdx` 逻辑，避免干扰单指左右滑动和页面上下滚动。

#### 6.2 视觉与信息展示规格
1. **顶部固定 OHLCV 详情栏（推荐主方案，不遮挡 K 线）**：
   - 在图表画布正上方固定一行紧凑等宽字体（`tabularFigures`）数据条：
     - **未悬停时**：默认展示最新一根 K 线数据；
     - **悬停时**：实时切换为 `_hoveredVisibleIdx` 对应 K 线数据，并微弱高亮背景色提示处于“查价态”；
   - **展示字段**：
     - 时间戳（按市场时区格式化：`1m/5m/30m` 显示 `MM-DD HH:mm`，`1d` 显示 `YYYY-MM-DD`）
     - `开`、`高`、`低`、`收`（股票 2 位小数；价格 `< 1` 的加密币种自动 4 位小数）
     - `涨跌`（相对前一根收盘价的涨跌额与涨跌幅 `%`，红绿着色；若为第一根则相对自身开盘价）
     - `量`（自动格式化 `K / M / 亿`）
     - `EMA9`（与均线同色）
2. **画布内十字准星与轴标签（`_MiniCandleChartPainter`）**：
   - **纵向虚线**：严格吸附到该 K 线的中心 `cx = idx * step + step * 0.5`，贯通主图与成交量副图；
   - **横向虚线**：贴齐该 K 线的收盘价 `yForPrice(bar.close)`（或跟随光标 `_hoverPos!.dy` 并在主图内限幅）；
   - **右侧价格轴**：
     - 预留右侧 `56px` 区域，绘制 3–4 档常驻水平网格价位；
     - 悬停时在横向虚线右端绘制一个反色胶囊标签，显示精确价格；
   - **底部时间轴**：
     - 预留底部 `18px` 区域，均匀显示当前视口左/中/右 3–4 个时间刻度；
     - 悬停时在纵向虚线底端绘制反色胶囊标签，显示当前 K 线精确时间；
   - **当前选中 K 线微高亮**：在 `cx` 处画一条极淡的竖向半透明底带（alpha `0.08`），让用户一眼锁定对应烛体与下方成交量柱。
3. **图表高度调整**：
   - 建议将画布高度从现有的 `172px` 适度提升至 `230–250px`（桌面端 `250px`，移动端 `210px`），给右侧价格轴、底部时间轴和成交量留出舒适呼吸感。

---

## 五、P2 界面细节收口（截图顺手发现）

### 问题 #7.1：「胜率 / 已平仓笔数」卡片告别 `待接入`
- **现状**：概览页 KPI 卡片写死 `待接入 / 0 胜 / 0 负 (0 笔)`。
- **方案**：
  - 后端 `gateway.go` 在生成 `GatewaySnapshot`（或 `service.go` 组装概览）时，从 `q_orders` / 已平仓记录聚合 `closed_trades`、`win_trades`、`loss_trades`、`realized_pnl`；
  - 前端当 `closedTrades == 0` 时展示 `暂无已平仓` + 副标题 `0 胜 / 0 负 (0 笔)`，有平仓后实时展示真实胜率百分比（如 `62.5%`）。

### 问题 #7.2：「美股工作台」卡片货币标注清晰化
- **现状**：截图顶部「美股工作台」直接显示 `9999 HKD`（复用 `futu_sim` 的 HKD 账户）。
- **方案**：
  - 在卡片内明确标注：`9,999 HKD（港美共享购买力 · 约 $1,282 USD）`（按固定参考汇率或后端提供的 `HKD/USD` 汇率换算），避免用户误以为美股资金单位错乱。

---

## 六、建议实施顺序与端到端验收清单

### 阶段 A：P0 止血修复（预计 1–2 小时）
1. 修复 `server/internal/quant/service.go` 的 `max_open_trades` 兼容解析 + 单测；
2. 修复 `server/internal/market/types.go` 的 `normalizeCrypto` + 前端加密预设格式 + 单测；
3. 后端补充 `PositionView` 实时盈亏与 `recent_intents`，前端在 `capital_quant_tab.dart` 接入 `QuantPositionsCard`（含一键平仓）与 `QuantRecentOrdersCard`。

### 阶段 B：富途行情联动与近 1 个月历史接口（预计 2–3 小时）
4. `adapter_http.go` 新增 `FetchHealth` 与 `Subscribe`，联通 Go 后端自动/手动订阅富途港美股；
5. 修复 `deploy/broker-futu/futu_client.py` 中 `lv1_hk`/`lv1_us` 硬编码问题，完善 `quant_connectors_dialog.dart` 的接入引导与细分状态徽章；
6. `feeder.go` 与 `api/server.go` 实现 `5m`/`30m`/`1d` 分周期近 1 个月历史拉取 + 短期缓存 + 内存最新 Bar 尾部合并，前端 `api_client.dart` 放宽默认 `limit` 至 `500`。

### 阶段 C：K 线专业交互与 UI 收口（预计 2–3 小时）
7. 重构 `quant_market_quote_card.dart` 为 `StatefulWidget`，实现视口拖拽平移、滚轮缩放、「回到最新」按钮、全量预计算 EMA9；
8. 实现桌面端鼠标悬停 / 移动端长按十字准星、顶部固定 OHLCV 详情条、右侧价格轴与底部时间轴；
9. 收口「胜率/已平仓笔数」真实统计与「美股工作台」港美共享购买力折算提示。

### 最终验收标准（Acceptance Checklist）
- [ ] 点击顶部「启动」不再报 `max_open_trades` JSON 错误；Freqtrade 模拟盘正常连接且显示实际持仓数/策略状态。
- [ ] 切换至「加密」工作台，默认选中 `CRYPTO:BTC/USDT` / `SOL/USDT` 立即渲染出完整 K 线图与共振评分，不再空白。
- [ ] 在港股/美股/加密工作台发起模拟单并审批后，页面立刻在「当前持仓」卡片中看到该笔持仓、成本价、现价与浮动盈亏，且可通过「发起平仓」闭环卖出；「近期委托与成交记录」同步可见。
- [ ] 打开「通道配置」→ 富途 Tab，可清晰看到 OpenD 连通性、验证码状态、港美股行情权限与订阅额度水位，点击「同步港美股订阅」后 Go 成功调用侧车 `/subscribe`。
- [ ] 在任意市场切至 `30m` 与 `日线`，可完整展示近 1 个月（日线近 3 个月）行情；鼠标左键按住可流畅左右拖动，滚轮可平滑缩放，点击「回到最新」可复位。
- [ ] 鼠标悬停在 K 线任意位置时，十字准星精准吸附 K 线，顶部实时展示该根 K 线的时间、开/高/低/收、涨跌幅、成交量与 EMA9，右侧价格轴与底部时间轴同步高亮。
- [ ] `go test ./...`（`server/`）与 `flutter test`（`client/`）全部通过，无回归错误。
