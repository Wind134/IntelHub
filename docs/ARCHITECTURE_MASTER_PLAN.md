# InformationPlatform：AI 驱动四市场信息与量化平台总方案

> **版本**：v1.2（2026-12-18）
> **适用项目**：`InformationPlatform`（Go 控制面 + SQLite WAL/FTS5 + Flutter Windows/Android 客户端 + Freqtrade 侧车 + 主备 HA）
> **文档用途**：作为项目演进的总蓝图与决策备忘录，记录**为什么这样设计、选用哪些开源库、如何控制成本与风险、以及分阶段如何落地**，方便未来随时回顾对照。

---

## 1. 目标与六条核心原则

这套系统的终极目标，是把现有的 AI 信息聚合平台，升级为一个**覆盖 A 股、港股、美股、加密货币四个市场、以稳定收益为第一要义的个人量化交易平台**。

为了让系统既好用又不会在半路因为复杂度失控，所有设计都围绕以下六条原则展开：

1. **稳定第一，不追暴利也不做高频**：不碰毫秒/纳秒级高频抢单，锚定 **1 分钟级闭合 K 线 + 多周期趋势共振（5m / 30m / 日线）**。核心目标是借助 AI 找到高质量的买入线索，并用严格的仓位与卖出规则守住回撤。
2. **保留现有轻量底座，绝不推倒重来**：现有的 Go 单体服务（`server/internal/*`）+ SQLite + Flutter 客户端非常轻快，继续作为整个系统的“大脑与总控台”。重型计算（历史回测、全市场特征扫描）和券商连接全部通过独立的 Sidecar（侧车进程）挂载，不引入 Kafka、MongoDB、PostgreSQL 等重型运维组件。
3. **线上轻量与离线研究物理分离**：实测现有美国主力 VPS 为 **2 核 CPU / 2.4 GiB 内存 / 14 GB 剩余磁盘**，因此主力 VPS 严格只跑轻量在线链路，各 systemd 服务配置 `MemoryMax`；重型离线回测与全市场 DuckDB 历史库固定部署在本地开发机或国内高配备机（`deploy/quant-lab`），盘中仅针对 Top 5–10 候选的轻量多周期 K 线合成直接在 Go 侧完成。
4. **AI 只做“参谋”，绝不直接碰钱**：大模型和情报分析模块只能生成“观察信号”或“下单意图”，物理上无法接触交易所或券商私钥。真正下单必须经过市场硬约束校验、正交风控闸门、资金与新鲜度检查，以及早期阶段的人工一键确认。
5. **多区域就近采集，不做跨洋数据库直写**：因地区网络环境差异，各市场行情由所在区域的边缘节点就近采集、本地缓存，压缩后推送回中心控制面；主库 SQLite **绝不持久化全市场 1m K 线流水**（规避单写锁 `writeMu` 竞争与热备/磁盘膨胀），仅保留轻量元信息与账本以维持现有主备同步（`internal/ha`），海量历史 K 线独立存放在离线节点的 DuckDB。
6. **极致控制固定成本**：优先复用手头已有的**富途账户（总资产 ≥ 10,000 港币）**与免费开源数据栈，把行情和软件订阅费压到 **¥0/月**，固定月开销仅保留必要的轻量云服务器和可控的大模型 API 费用。

---

## 2. 整体系统架构（四层解耦与算力隔离）

系统按职责与算力负载拆分为四个互不干扰的层次：

```mermaid
flowchart TB
    subgraph Edge["1. 区域边缘采集与轻量在线执行层"]
        CN["CN-Edge 大陆/本地节点<br/>AKShare + BaoStock + 中文财经快讯"]
        US["US-Primary 现有美国主力 VPS (2C / 2.4G / 14G可用)<br/>轻量在线链路: 单活 FutuOpenD + broker-futu + Freqtrade(OKX主)<br/>systemd MemoryMax 资源隔离"]
    end

    subgraph Core["2. 中心控制面 Go 单体 (server/internal)"]
        MKT["market 子域: 统一标的 / 日历 / 内存环形缓冲(3-5天 1m) / 分市场独立新鲜度"]
        AI["情报漏斗 (pipeline / scorer / capital)<br/>95% 规则过滤 + Top 5–10 按需多空质疑"]
        RISK["quant 子域: 分账户正交风控 / PDT与Lot Size护栏 / TrdEnv硬核验 / 围栏网关"]
        LEDGER["ledger 子域: 零Token影子账本 / 哈希审计 / 5分钟持仓对账"]
        DB[("SQLite WAL/FTS5<br/>情报 / 冻结信号 / 账本 / 审计<br/>(零全市场 1m 流水)")]
    end

    subgraph Lab["3. 离线研究与回测侧车 (deploy/quant-lab · 本地/国内高配机)"]
        DUCK[("DuckDB + Polars<br/>版本化原始不复权 1m/日线库 + 动态 Point-in-Time 复权")]
        ENG["czsc 离线结构研究 + vectorbt (Py3.11) 防过拟合回测"]
    end

    subgraph Client["4. 客户端与容灾层"]
        UI["Flutter Windows / Android 客户端<br/>TTL审批卡片 + Kill Switch + AI胜率榜"]
        HA["HA-Standby 异地备机<br/>SQLite 增量同步 + OpenD 严格冷待命<br/>standby_active 默认 HA-SafeMode 禁开新仓"]
    end

    CN -->|"WireGuard/mTLS 推送 1m 闭合K线"| MKT
    US <-->|"Loopback 1m 闭合K线 / 签名下单意图 / 5分钟对账"| MKT
    US <-->|"下单执行与持仓回执"| RISK
    MKT --> AI
    AI -->|"Top 5–10 高分候选"| MKT
    MKT -->|"Go 轻量多周期共振确认"| RISK
    RISK --> LEDGER
    LEDGER <--> DB
    LEDGER -->|"推送带TTL待审批卡片"| UI
    UI -->|"人工批准 / 一键急停"| LEDGER
    ENG -->|"定期导出已验证参数/白名单规则"| RISK
    DUCK <--> ENG
    DB -.->|"internal/ha 同步"| HA
```

### 各模块与现有代码目录的对应关系

| 目录 / 服务 | 运行节点与技术栈 | 职责说明 |
| :--- | :--- | :--- |
| `server/internal/model` & `store` | 主力 VPS · Go + SQLite | 统一四市场标的代码、1 分钟行情元数据、冻结 AI 信号、影子账本、下单意图与哈希审计日志 |
| `server/internal/market`（新增） | 主力 VPS · Go | 独立行情域：四市场交易日历与夏令时、**按市场独立隔离的 90s/30s 新鲜度守卫**、**内存环形缓冲（保留 3–5 天 1m K 线，不落主库 SQLite）**与盘中 Top 5–10 候选的轻量 1m→5m/30m/日线合成 |
| `server/internal/ledger`（新增） | 主力 VPS · Go | 独立账本域：零 Token 影子账本、防篡改哈希审计链、5 分钟实盘/模拟盘持仓资金对账与异常冻结 |
| `server/internal/pipeline` & `scorer` & `capital` | 主力 VPS · Go | 现有情报抓取与资金流模块；升级为“95% 噪音规则过滤 → Top 5–10 候选按需调用大模型做多空质疑” |
| `server/internal/quant` | 主力 VPS · Go | 聚焦风控与执行网关：**分账户正交定仓**、美股 PDT / 港股 Lot Size / A 股 T+1 护栏、`HA-SafeMode`、TTL 审批门控、侧车 `TrdEnv`/`dry_run` 一致性核验与围栏下单网关 |
| `server/internal/ha` | 主备节点 · Go | 保持主备 SQLite 同步；新增约束——备机默认不启动 `FutuOpenD`，且若因网络波动升为 `standby_active`，量化网关默认进入 **`HA-SafeMode` 禁止开新仓**，需人工核验解除 |
| `deploy/broker-futu`（新增） | 主力 VPS · Python | 封装富途官方 SDK 与单活 `FutuOpenD`，管理 300 实时额度（含 1 分钟退订冷却期）、快照初筛、**实效 `TrdEnv`（`SIMULATE`/`REAL`）状态上报**、模拟盘主动盯盘止损与断线告警 |
| `deploy/freqtrade`（现有） | 主力 VPS · Python | 独立加密货币执行侧车，**保持现有 OKX 主通道**（美国 VPS 零代理直连），币安保留为未来扩展备选 |
| `deploy/quant-lab`（新增） | **本地/国内高配机** · Python 3.11 | 嵌入 DuckDB、Polars、czsc、vectorbt，负责海量原始不复权历史数据、Point-in-Time 动态复权与离线防过拟合回测 |
| `deploy/edge-collector`（新增） | 大陆备机/本地 · Go / Python | 负责 A 股多源采集、本地环形缓冲与断网补传 |
| `client/`（现有） | 双端 · Flutter | 新增带 TTL 与价差校验的交易审批卡片、全局 Kill Switch、多周期共振视图与 AI 信源 Forward 真实胜率榜 |

---

## 3. 开源库与参考项目完整选型清单

为了兼顾开发效率与开源协议合规，所有外部项目分为三类处理：**MIT / Apache-2.0 / BSD 库直接嵌入 Sidecar；GPL-3.0 项目仅作为独立进程隔离运行或只借鉴设计思想（不拷贝源码）；过重或协议受限的框架明确排除。**

### 3.1 直接嵌入项目的开源库（依赖级集成）

| 开源库 | 开源协议 | 落位目录 | 选用理由与核心用途 |
| :--- | :--- | :--- | :--- |
| [DuckDB](https://github.com/duckdb/duckdb) | MIT | `deploy/quant-lab` | 零运维嵌入式列式数据库，仅存四市场**原始不复权**历史 OHLCV 与独立除权除息事件表，避免把主库 SQLite 与主力 VPS 磁盘撑爆 |
| [Polars](https://github.com/pola-rs/polars) | MIT | `deploy/quant-lab` | 比 Pandas 快一个数量级的向量化数据处理库，配合 DuckDB 做分钟线清洗与 Point-in-Time 动态前复权计算 |
| [vectorbt](https://github.com/polakowo/vectorbt) | Apache-2.0（含 Commons Clause） | `deploy/quant-lab` | 离线高速向量化回测引擎，用来跑 **Walk-Forward（滚动样本外测试）** 和**参数高原检验**。**注意：免费开源版已停止积极更新，需在 `deploy/quant-lab` 锁定 Python 3.11 独立虚拟环境**以避免 `numba/numpy` 在高版本 Python 的编译兼容问题 |
| [czsc](https://github.com/waditu/czsc) | MIT | `deploy/quant-lab` | Rust 内核驱动的 `BarGenerator`，用于离线多周期结构研究与回测校验（盘中线上轻量合成由 Go `internal/market` 承担，不在 2.4GB VPS 常驻 Python 算力） |
| [py-futu-api](https://github.com/FutunnOpen/py-futu-api)（[官方文档](https://open.futunn.com/api/overview)） | Apache-2.0 | `deploy/broker-futu` | 富途官方 Python SDK，配合单活 `FutuOpenD` 承接港美股免费实时 1m 行情、模拟盘（`TrdEnv.SIMULATE`）与实盘下单 |
| [AKShare](https://github.com/akfamily/akshare) | MIT | `deploy/edge-collector` | 免费获取 A 股实时/历史行情、龙虎榜、筹码、除权除息事件与板块资金流 |
| [BaoStock](https://pypi.org/project/baostock/)（[官网](https://www.baostock.com/mainContent)） | BSD | `deploy/edge-collector` | 完全免费、无积分限制的 A 股长期 5m/日线历史数据源（含不复权与复权因子），用于日终数据核对与长期基线回测库 |
| [yfinance](https://github.com/ranaroussi/yfinance) | Apache-2.0 | `deploy/quant-lab` | 免费拉取港美股**日线 / 60m 中长周期历史数据及分红拆股事件**入 DuckDB（注意：`yfinance` 的 1m 接口硬限制仅最近 7 天、5m–30m 仅 60 天，因此不用于长期 1m 回测） |
| [Freqtrade](https://github.com/freqtrade/freqtrade) | GPL-3.0（独立进程隔离） | `deploy/freqtrade` | 沿用现有加密货币交易侧车，通过 API 与 Go 控制面解耦，不影响主程序协议 |

### 3.2 移植逻辑或借鉴架构的参考项目

| 参考项目 | 协议与使用边界 | 我们吸收的核心精华 | 落位位置 |
| :--- | :--- | :--- | :--- |
| [KHunter](https://github.com/ling-0729/KHunter) | MIT（可直接移植逻辑） | **卖出规则族**（固定止损、ADX 弹性移动止损、持仓过期、亏损冷却）、**大盘 ADX 分档控仓**、**板块拥挤度停买/卖出**、**严格数据闸门** | `server/internal/quant` |
| [hikyuu](https://github.com/fasiondog/hikyuu) | MIT（借鉴设计） | **策略正交拆解**：把大盘环境（EV）、买入信号（SG）、资金管理（MM）、止损止盈（ST/TP）彻底拆开独立配置 | `server/internal/quant` |
| [tick-stock-panel](https://github.com/shy3130/tick-stock-panel) | MIT（借鉴数据设计） | **版本化数据快照**、Point-in-Time 动态前复权、共享行情矩阵加速参数扫描 | `deploy/quant-lab` |
| [OSkhQuant](https://github.com/khscience/OSkhQuant) | 借鉴规范 | 1 分钟 K 线严格对齐**柱体收盘时间戳**、DuckDB 单写锁治理与数据完整性检查 | `deploy/quant-lab` & `server/internal/market` |
| [Vibe-Trading](https://github.com/HKUDS/Vibe-Trading) | 借鉴闭环设计 | **影子账户**、**零 Token 日终结算**（盈亏全靠代码算，仅异常回撤时调 LLM 诊断）、为最终报告预留独立 Token 预算 | `server/internal/ledger` |
| [AI-Trader](https://github.com/HKUDS/AI-Trader) | 借鉴风控边界 | **行情新鲜度守卫**（超时行情拒绝下单）、美东夏令时时区校验、**新闻时间线截断与 Forward-Only 防 LLM 记忆污染**、信号层与执行层物理隔离 | `server/internal/market` & `quant` |
| [QuantDinger](https://github.com/OpenByteInc/QuantDinger) | 仅借架构（不搬重栈） | **围栏式下单网关（Fenced Gateway）**、收盘 K 线事件分发、定时持仓对账（Reconciliation） | `server/internal/quant` & `ledger` |
| [ai-hedge-fund](https://github.com/virattt/ai-hedge-fund) | 借鉴审计与门控 | **哈希链防篡改模拟账本**、带 TTL 人工审批门控、全局 Kill Switch | `server/internal/ledger` & `client/` |
| [daily_stock_analysis](https://github.com/ZhuLinsen/daily_stock_analysis) | 借鉴容灾思路 | 多数据源自动降级、多搜索引擎新闻抓取降级 | `deploy/edge-collector` |
| [go-stock](https://github.com/ArvinLovegood/go-stock) | GPL-3.0（**仅借思路，不抄代码**） | 多指标技术共振扫描、AI 推荐标的后续真实收益率追踪（对比大盘基准做 Forward 评测） | `server/internal/scorer` |
| [TradingAgents-CN](https://github.com/hsliuping/TradingAgents-CN) | 仅借思路（不搬 Mongo/Redis） | 仅对每日 Top 5–10 高分候选标的按需触发轻量多空辩论，平衡深度与 Token 成本 | `server/internal/scorer` |
| [vnpy](https://github.com/vnpy/vnpy) | MIT（后续扩展参考） | 成熟券商网关抽象（未来若需接入盈透 IBKR 或 A 股合规 `miniQMT` 时直接参考） | `deploy/` |

### 3.3 明确不采用的项目（备查留档）

- [QuantConnect/Lean](https://github.com/QuantConnect/Lean)：C#/.NET 生态与现有 Go + Python + Flutter 栈割裂太重，维护成本高。
- [nautilus_trader](https://github.com/nautechsystems/nautilus_trader)：面向纳秒级高频交易设计，1 分钟级波段场景属于严重过度设计，且协议为 LGPL-3.0。
- [rqalpha](https://github.com/ricequant/rqalpha)：非商业许可受限，且核心生态重度绑定付费数据服务 RQData。
- [FinGPT](https://github.com/AI4Finance-Foundation/FinGPT)：在当前强通用云端模型面前，个人自建 GPU 微调金融小模型的性价比极低。

---

## 4. 四市场通道定型与富途避坑设计

| 市场 | 实时 1m 行情与动态订阅 | 历史回测库与全市场初筛（DuckDB） | 交易执行侧车 |
| :--- | :--- | :--- | :--- |
| **港股** | 富途 `FutuOpenD`（账户免费额度） | `yfinance`（日线/60m 与除权事件）+ Phase 1 起自采落盘 1m 库 | `deploy/broker-futu`（先模拟盘后实盘） |
| **美股** | 富途 `FutuOpenD`（账户免费额度） | `yfinance`（日线/60m 与除权事件）+ 可选 Alpaca 免费历史分钟线 + 自采 1m 库 | `deploy/broker-futu`（先模拟盘后实盘） |
| **A 股** | `AKShare`（大陆认证富途 LV1 可作核心股校验） | `BaoStock`（5m/日线历史）+ `AKShare`（资金流与除权事件）+ 自采 1m 库 | 前期纯影子盘 + Flutter 半自动提醒 |
| **加密货币** | **保持现有 OKX V5 + Binance Vision 现货 + Hyperliquid**（零代理直连） | OKX / `data-api.binance.vision` 免费历史 1m/1h K 线 | 复用现有 `deploy/freqtrade`（默认 OKX，币安作未来备选） |

### 4.1 专门针对富途（资产 ≥ 1 万港币）的 6 条工程铁律

你的富途账户自动享有 **300 实时订阅额度 + 300（7 天滚动）历史 K 线额度**，在 `deploy/broker-futu` 中必须严格落实下面六条设计，彻底避开富途 API 的所有常见坑：

1. **前置核验 OpenAPI 实时 LV1 权限**：开建 `broker-futu` 前先在富途牛牛 App 确认港股/美股 OpenAPI LV1 实时行情权限与交易风险测评均已激活，确保 `FutuOpenD` 非延迟行情状态。
2. **单只标的只占 1 个实时额度**：只订阅 `SubType.K_1M`（1 分钟 K 线），不要同时订阅十档盘口、逐笔成交或经纪队列，把 300 额度全部用在刀刃上，实打实同时监控 **240+ 只标的**。
3. **盘中批量初筛走快照并严格遵守频控**：富途 `get_market_snapshot` 单次可批量拉取最多 **400 只标的快照**且不占用 300 实时订阅池，**但有 30 秒最多 60 次接口限频**；扫描调度需强制节流，只有通过初筛或被 AI 情报命中的股票才加入实时订阅。
4. **LRU 动态池显式计入「1 分钟退订冷却期」**：富途调用 `unsubscribe` 退订后需等待 **1 分钟** 才实际释放额度。因此将 300 额度拆为「常驻池 60 个（大盘指数 + 当前持仓 + 长期白名单）」+「AI 动态池 180 个」+「退订冷却缓冲池 60 个」，缓冲池专门吸收 1 分钟冷却期占位，杜绝订阅失败报错。
5. **模拟盘止损主动盯盘、实效 `TrdEnv` 硬核验 & OpenD 断线告警**：富途 `TrdEnv.SIMULATE` 模拟盘不支持部分条件单及美股盘前盘后交易，模拟盘固定/移动止损必须由 **Go 控制面 / `broker-futu` 收到 1m 闭合 K 线后主动盯盘触发市价平仓**。同时沿用 `v2.4.1` Freqtrade `dry_run` 防误启动经验：`broker-futu` 须实时回报实效 `TrdEnv`（`SIMULATE` / `REAL`），Go 侧启用 `DryRunOnly` 时若侧车处于 `REAL` 则**硬拒绝启动或下单**；并接入 OpenD 心跳监控，断线或触发验证码立即推送告警。
6. **`FutuOpenD` 严格单活 + HA 备机 `HA-SafeMode` 禁开新仓**：`FutuOpenD` 只能运行在 **1 台固定静态 IP 的现有美国主力 VPS** 上（避免频繁换 IP 触发验证码）。异地 `HA-Standby` 备机平时绝对不启动 OpenD 进程，且即使因网络抖动触发 HA 仲裁升为 `standby_active`，量化下单网关默认进入 **`HA-SafeMode`（只监控、仅允许平仓/止损、严禁开新仓）**，必须待人工排查确认无双主脑裂后再手动解除。

### 4.2 加密货币当前方案与未来币安扩展预留

- **当前零折腾方案（适配现有美国 VPS）**：继续沿用现有 `server/internal/capital/collector_crypto.go` 的 **OKX V5 + Binance Vision 现货（`data-api.binance.vision`）+ Hyperliquid DEX + DeFiLlama** 全链路美国机零代理直连方案，执行侧继续用 `deploy/freqtrade`（默认 OKX），稳定且零额外代理成本。
- **币安（Binance）作为未来备选预留**：币安主站交易与合约接口（`api.binance.com` / `fapi.binance.com`）对美国 IP 返回 `451` 地区封锁，且国内机器裸连标准 API 稳定性不足。代码层已保留 `CRYPTO_PROXY_URL` 与 Freqtrade 交易所配置位；未来如果你购置了非受限区（如日本/欧洲）静态 IP 节点或独立固定出口，无需改动上层策略，改一行配置即可将币安切为主通道或双所并行。

---

## 5. 从“一条新闻”到“安全下单”的完整闭环

### 5.1 数据底线：口径统一、动态复权与新鲜度守卫
- **统一标的命名与交易元数据**：`CN:600519.SH`、`HK:00700.HK`、`US:AAPL.US`、`CRYPTO:BTC/USDT`，每只标的绑定 `lot_size`（每手股数）、`price_step`（最小变动价位）、`currency`（计价币种）。
- **原始不复权存储 + Point-in-Time 动态复权**：所有来源的历史与实时 K 线在 DuckDB 统一以**原始不复权 OHLCV** + **独立除权除息表（`corp_actions`）** 落盘；需要计算技术指标或回测时，严格按“当时视角”做 Point-in-Time 前复权，**严禁将不同来源的已复权与未复权 K 线直接拼接**，避免除权日产生虚假暴跌触发错误止损。
- **统一时间标准**：所有 1 分钟 K 线均记录**柱体收盘的 UTC 毫秒时间戳**，内置四市场交易日历与美股夏令时自动切换，消除跨时区错位。
- **在线内存环形缓冲 + SQLite 零全市场 1m 流水**：Go `internal/market` 在**内存环形缓冲**保存最近 3–5 天的 1m 闭合 K 线，支撑盘中多周期实时合成；**严禁将全市场 1m K 线高频写入主库 `intel_hub.db`**（保护 `writeMu` 写锁与每日 `VACUUM INTO` 热备效率），SQLite 仅保存标的元信息、冻结 AI 信号、影子账本、审批单与审计日志，全量 1m 行情按固定周期批归档至离线 `quant-lab` DuckDB。
- **按市场独立隔离的新鲜度守卫**：交易时段内，若某市场超过阈值（A/港/美股 **90 秒**、加密 **30 秒**）未收到新推送，仅将该**单个市场**标记为过期（`STALE`）并拒绝该市场新开仓，**绝不连坐冻结其他正常市场**（例如 `CN-Edge` 断连或 AKShare 盘中限流退避时，不影响美港股与加密正常执行）。
- **严格数据闸门**：回测或盘前检查若发现复权因子、交易日历或昨日收盘数据缺失，直接报错终止并提示缺失项，绝不带病运行。

### 5.2 五级漏斗流水线（既控成本，又防幻觉与市场违规）
1. **第一级：低成本信息初筛（Go `pipeline`）**
   用规则引擎、资金流异动（`internal/capital`）和低价模型过滤掉 95% 的市场噪音，只留下真正有潜在催化的事件（财报超预期、大额回购、核心业务突破、主力资金异常流入等）。
2. **第二级：按需多空质疑与信号冻结（Go `scorer`）**
   每天只对评分最高的 **Top 5–10 只候选标的**调用主力大模型，让模型同时输出“看多逻辑、证伪条件（什么情况下逻辑失效）、建议观察周期、置信度”，并写入不可变时间线快照，严格受客户端「月度预算熔断保护」开关控制。
3. **第三级：Go 轻量多周期共振确认（Go `internal/market`）**
   AI 看好的股票绝不直接追买，由 Go 对 Top 5–10 候选实时把 1m K 线合成为 **5m / 30m / 日线**（无需在 VPS 常驻 Python 引擎），验证大周期趋势未走坏且小周期缩量回踩企稳或放量突破，过滤“利好兑现反手砸盘”陷阱。
4. **第四级：正交风控、市场硬规则与卖出规则族（Go `quant`）**
   - **大盘环境控仓（EV）**：根据对应市场大盘的趋势强度（ADX）与波动率分档限制总仓位；弱势震荡期自动将总仓位上限压低至 30% 甚至空仓。
   - **板块拥挤度闸门**：当某板块短期超额涨幅或成交占比进入历史极端过热区（如 96% 分位停买、99% 分位强制减仓）时，自动拦截追高信号。
   - **市场硬规则护栏（开仓前强制拦截）**：
     - **美股 PDT 计数器**：当美股账户净值 `< $25,000` 时，系统硬跟踪连续 5 个交易日内的日内买卖次数（严格限制 `≤ 3 次`），当日卖出额度将耗尽时禁止发出超短线买单，预留至少 1 次用于紧急硬止损，防止账户被锁 90 天；
     - **港股整手（Lot Size）与 A 股 T+1**：按 ATR 反推股数时，港股必须按该标的真实 `lot_size`（100~数千股）**向下取整**——**若哪怕只买 1 手，其止损亏损也超过总资金的 1%，则直接放弃该信号**；A 股规则显式屏蔽当日买入股的日内卖出逻辑，并校验涨跌停无法成交状态。
   - **分账户多币种定仓（MM）与统一购买力校验**：严禁将 A 股（RMB）、富途（HKD/USD 共享账户，≥ 1 万港币起）与 OKX（USDT）合并为一个虚拟资金池。各执行账户**独立核算净值与风险预算**，按标的近期 ATR 反推买入股数，确保**单笔止损亏损不超过「所属执行账户净值」的 0.5%–1%**；港美股在富途侧统一按基准汇率折算校验账户可用购买力与保证金余额。
   - **卖出规则族（ST/TP）**：固定止损线 + 随趋势强弱自动松紧的弹性移动止损 + **持仓过期**（横盘超 N 天未达预期收益自动离场，避免死扛）+ **亏损冷却期**（某只标的止损后 N 天内禁止再次买入，防止情绪化接飞刀）。
5. **第五级：围栏下单、TTL 人工审批与定时对账**
   - 任何交易都先生成带唯一幂等 ID、所属 `AccountID`、**审批过期时间戳（默认 TTL = 5 分钟）**、意图锚定参考价、最大可接受滑点与强制止损价的 `OrderIntent`，并强制校验：**① 非 `HA-SafeMode` 冻结态；② 侧车实效模式（`TrdEnv` / `dry_run`）与本地 `DryRunOnly` 一致；③ 防反手冲突（持有空单时禁止直接开多，须先平后开）**。
   - 推送至 **Flutter 客户端审批卡片**，展示催化原因、多周期形态、拟买股数（含整手数）、止损价与剩余审批倒计时；**前期必须人工一键批准才发给执行侧车**。
   - **审批滑点熔断与保护性限价**：用户点击批准时，若 `OrderIntent` 已超 TTL 自动作废；若当前最新市价相对意图生成价偏离超过容忍阈值（默认 `1.0%`）直接拒单并提示；发往券商统一使用保护性限价单（Limit Order）。
   - 客户端顶栏常驻全局 **Kill Switch（一键撤销所有挂单并暂停新开仓）**；Go `internal/ledger` 每 **5 分钟**向富途/Freqtrade 拉取一次真实持仓和可用资金做对账，只要发现本地账本与真实账户不一致，立刻冻结自动开仓并推送强提醒。

### 5.3 回测双轨验证、零 Token 影子账本与 Forward 胜率追踪
- **回测明确分双轨，杜绝 LLM 记忆污染**：
  - **纯量化规则回测（历史 2–5 年）**：在 `deploy/quant-lab` 跑大盘 ADX 控仓 + 多周期共振 + ATR 定仓 + 卖出规则族的长期历史 Walk-Forward 与参数高原验证（美股用 `yfinance` 日线/60m 与可选 Alpaca 分钟线，A 股用 `BaoStock` 5m/日线，加密用 Binance Vision 1m）。
  - **AI 信号仅做 Forward-Only 前瞻验证**：严禁用现行大模型事后给半年前的新闻打分（大模型预训练记忆已包含后续涨跌，会严重虚增胜率）。系统从 Phase 0/1 开始冻结落库每条真实产生的 AI 信号，用真实时间流逝验证 Alpha。
- **影子盘 + 富途模拟盘双轨运行**：所有通过风控的信号同时写入 Go `internal/ledger` 影子账本（按最差滑点 + 真实双边费率/港股 0.1% 印花税扣费）和富途 `TrdEnv.SIMULATE` 模拟盘。
- **日终结算 0 Token**：每天收盘后的净值、胜率、最大回撤、相对大盘超额收益全部由 Go 代码确定性算出，**不花一分钱大模型费用**；只有出现连续 3 笔止损或单日异常回撤时，才自动调用一次大模型做错题复盘。
- **AI 信源优胜劣汰**：系统长期记录每条冻结 AI 买入信号发出后第 1、5、20 个交易日跑赢基准（沪深300 / 恒指 / SPY / BTC）的概率，持续淘汰胜率低的资讯源和 Prompt 模板。

---

## 6. 多区域部署与月度费用规划

原则：**直接复用你手头现有的美国主力 VPS（2C / 2.4GB RAM / 14GB 可用磁盘）和本地/国内备机，前 3 个月研发与影子盘期新增服务器费用为 ¥0；主力 VPS 严格配置 `systemd MemoryMax` 防止爆内存，重度历史库与离线回测固定跑在本地开发机或国内高配机。**

| 阶段 | 服务器拓扑方案 | 行情与开源软件 | 大模型 API | 新增固定月费用 |
| :--- | :--- | :--- | :--- | :--- |
| **研发与影子盘期（第 1–3 个月）** | **现有美国主力 VPS**（跑 Go 主控 + 单活 OpenD + `broker-futu` + OKX Freqtrade，轻量常驻）+ **本地/国内备机**（跑 A 股 CN-Edge 与 `quant-lab` DuckDB/vectorbt 离线回测） | **¥0**（富途 300 额度 + OKX/Binance Vision + AKShare / BaoStock / yfinance） | ¥15–¥30/月 | **约 ¥15–¥30 / 月（零新增服务器费）** |
| **全天候实盘高可用期（第 4 个月起）** | 上述现有美国主力 VPS + **国内轻量云 2C2G**（24×7 跑 A 股 CN-Edge，约 ¥25–¥40/月）+ **异地轻量机 1C2G**（HA 冷备，OpenD 待命，约 ¥15–¥25/月） | **¥0**（同上） | ¥25–¥50/月 | **约 ¥65–¥115 / 月（含新增备机）** |

---

## 7. 五阶段实施路线图与硬性晋级门槛

**核心纪律：上一阶段的验收门槛不达标，绝不进入下一阶段；Phase 3 双轨模拟盘未满 30 个交易日，绝不接入真实资金。**

| 阶段 | 预计周期 | 核心交付内容 | 晋级硬门槛（验收标准） |
| :--- | :--- | :--- | :--- |
| **Phase 0：契约与安全底座** | 第 1 周 | 拆出 `internal/market`、`internal/ledger`、`internal/quant` 三子域；落地四市场统一标的（含 `lot_size`、`currency`）、UTC 1m 内存环形缓冲（SQLite 不存 1m 流水）、**分市场独立新鲜度状态机**、**分账户风控定仓口径**、`HA-SafeMode` 护栏、美股 PDT 计数器、审批 TTL 与新 SQLite 表迁移 | 模拟注入单市场过期（不影响其余市场）、`HA-SafeMode` 禁开新仓、超 PDT 限额、单手超账户 1% 风险、过期审批、`TrdEnv` 冲突 100% 拦单；单测全绿 |
| **Phase 1：数据与富途侧车** | 第 2–4 周 | 核验富途 OpenAPI 权限后上线 `deploy/broker-futu`（单活 OpenD + 300 额度 LRU 含 1m 冷却池 + 快照 30s/60次频控 + `TrdEnv` 实效核验 + 断线验证码告警）、`deploy/edge-collector`（A 股含 `CN-Edge` 降级退避）、`deploy/quant-lab`（本地/国内机 DuckDB 原始库 + Point-in-Time 复权） | 连续 7 个交易日四市场 1m K 线完整率 ≥ 99.8%；模拟 300 额度频繁换仓触发 1m 冷却不报错；`CN-Edge` 断网仅冻结 A 股、恢复后自动补全 |
| **Phase 2：双轨回测与 Forward 追踪** | 第 5–7 周 | Go `internal/market` 上线轻量 1m→5m/30m/日线共振；`scorer` 升级 Top 5–10 多空质疑并冻结 AI 信号开始 Forward-Only 评估；离线 `quant-lab`（Python 3.11 + vectorbt）跑纯技术规则回测 | 纯技术规则完成 ≥ 2 年 Walk-Forward 回测且参数邻域呈稳定正期望（无孤岛过拟合）；AI 信号冻结追踪链路稳定入库 |
| **Phase 3：风控引擎与双轨影子盘** | 第 8–11 周 | 移植 `hikyuu` 正交风控与 `KHunter` 卖出规则族，打通 `internal/ledger` 零 Token 影子账本与富途 `TrdEnv.SIMULATE` 模拟盘（含主动盯盘止损）联调 | 连续稳定运行 **≥ 30 个交易日**；最大回撤股票 ≤ 6%、加密 ≤ 10%；无漏止损、无复权断层误判或 PDT 违规 |
| **Phase 4：渐进实盘与多区域 HA** | 第 12 周起 | Flutter 上线带倒计时与滑点保护的审批卡片、全局 Kill Switch 与 AI Forward 胜率榜；启用 5 分钟对账；按 **加密（5–10%小仓）→ 港美股（富途半自动）→ A 股（信号/半自动）** 渐进上线 | 小仓位实盘连续 2 周账本对账零偏差、风控与滑点拦截 100% 准确后，再逐步放开资金上限 |

---

## 8. 未来回顾自查清单（每次迭代前核对）

以后无论你推进到哪个阶段，每次改策略或加功能前，回头核对这 8 条底线即可防止跑偏：

1. **防偷看未来与 LLM 记忆污染**：纯规则回测是否严格截断未来数据与复权事件？AI 策略评估是否坚持 Forward-Only（绝不用当前模型事后评测历史新闻）？
2. **防过拟合**：新策略在 `vectorbt` 里微调参数 ±15% 后，收益是否依然平稳，而不是换个参数就崩？
3. **防额度爆炸**：新加的港美股监控有没有突破富途 300 实时额度（含 1 分钟退订冷却池）、snapshot 30s/60次频控或 7 天 300 历史额度？
4. **防多机踢线与 HA 误切换开仓**：新增服务器或切换 HA 备机时，是否确保全网同一时刻最多只有 **1 个** `FutuOpenD` 进程在运行？备机升为 `standby_active` 时 `HA-SafeMode` 是否默认锁死开新仓？
5. **防市场硬规则违规与滑点失控**：美股账户 `< $25,000` 时 PDT 计数器是否生效？港股是否按 `lot_size` 向下取整且单手超所属账户 1% 风险直接拒单？人工审批是否校验 5 分钟 TTL、市价偏离熔断与 `TrdEnv`/`dry_run` 一致性？
6. **防 VPS 内存、写锁与磁盘爆表**：重计算与海量 1m K 线是否都隔离在离线机 `quant-lab`？主库 SQLite 是否严守不落全市场 1m 流水？主力 2.4GB VPS 各服务是否配置了 `MemoryMax`？
7. **防失控亏损**：单笔最大止损是否按「所属执行账户独立净值」锁死在 1% 以内？Kill Switch、分市场新鲜度隔离和 5 分钟持仓对账是否正常工作？
8. **防成本失控**：大模型日均调用是否仍在漏斗控量内？日终结算是否保持 0 Token？
