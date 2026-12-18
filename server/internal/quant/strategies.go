package quant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"intel-hub/internal/market"
)

const settingKeyMarketStrategies = "quant_market_strategies"

// MarketStrategySpec describes an orthogonal quant strategy template applicable to one or more markets.
type MarketStrategySpec struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Markets          []market.Market `json:"markets"`
	Style            string          `json:"style"`
	RiskLevel        string          `json:"risk_level"`
	Timeframes       string          `json:"timeframes"`
	Summary          string          `json:"summary"`
	DetailGuide      string          `json:"detail_guide"`
	EVRule           string          `json:"ev_rule"`
	SGRule           string          `json:"sg_rule"`
	MMRule           string          `json:"mm_rule"`
	STTPRule         string          `json:"st_tp_rule"`
	ValidationStatus string          `json:"validation_status"`
}

// MarketStrategyState exposes the live active strategy and orthogonal EV/ST-TP thresholds per market.
type MarketStrategyState struct {
	Market           market.Market  `json:"market"`
	ActiveStrategyID string         `json:"active_strategy_id"`
	Regime           RegimeExposure `json:"regime"`
	ExitCfg          ExitConfig     `json:"exit_cfg"`
	CrowdingStopPct  float64        `json:"crowding_stop_pct"`
	CrowdingTrimPct  float64        `json:"crowding_trim_pct"`
}

// MarketStrategyCatalog returns curated orthogonal strategy definitions spanning CN, HK, US, and CRYPTO.
func MarketStrategyCatalog() []MarketStrategySpec {
	return []MarketStrategySpec{
		{
			ID:         "CNFlowRotationTPlus1",
			Name:       "A 股主力资金轮动 · T+1 波段",
			Markets:    []market.Market{market.MarketCN},
			Style:      "资金流共振 + 5m/30m 缩量回踩",
			RiskLevel:  "稳健",
			Timeframes: "5m / 30m / 日线",
			Summary:    "结合 ETF/北向/政策催化异动，在大盘 ADX 处于中性或趋势期筛选 30m 多头未破且 5m 缩量企稳的 A 股标的，强制适配 T+1 与涨跌停拦截。",
			DetailGuide: "适用行情：结构性慢牛与主流主线轮动（ADX >= 18）。\n" +
				"核心入场：一手公告/ETF净申购催化 -> Go 30m EMA9>=EMA21 且 5m 缩量回踩 EMA21 企稳 -> 共振分 >= 70。\n" +
				"风控与退场：开仓按 100 股整手向下取整且单笔最大止损 <= 账户净值 1%；当日买入禁止任何 T+0 卖出，次日起启用 2x ATR 固定止损、ADX 弹性移动止盈与 10 日滞涨离场。\n" +
				"避坑重点：大盘 ADX < 18 或波动率 >= 4.5% 自动压缩总仓位上限至 30%/0%；板块拥挤度 >= 96% 禁止追高。",
			EVRule:           "ADX >= 25 满仓上限 100%；18~25 上限 60%；<18 限 30%；高波动 >=4.5% 清零避险",
			SGRule:           "30m/1d 多头未破 + 5m 缩量回踩 EMA21 或放量突破 EMA9 (共振 >= 70)",
			MMRule:           "cn_shadow 独立净值定仓 <=1%；100 股整手；严禁当日 T+0；涨跌停拒单",
			STTPRule:         "2x ATR 硬止损 + ADX 弹性移动止盈(弱 1.8% / 强 3.5%) + 10 日滞涨离场 + 3 日冷却",
			ValidationStatus: "离线 BaoStock 2年+ Walk-Forward 待检 / 影子盘运行中",
		},
		{
			ID:         "HKUSAdxMomentumSwing",
			Name:       "港美股 ADX 趋势动量波段",
			Markets:    []market.Market{market.MarketHK, market.MarketUS},
			Style:      "多周期趋势突破 + 弹性追踪止盈",
			RiskLevel:  "平衡",
			Timeframes: "5m / 30m / 1d",
			Summary:    "针对港股（整手+0.1%印花税）与美股（PDT 计数器+美东 DST）设计，依托 SEC/港交所一手催化与 30m ADX 趋势强度过滤假突破。",
			DetailGuide: "适用行情：财报超预期、大额回购或行业景气爆发后的主升趋势。\n" +
				"核心入场：多周期共振 >= 70 分 + 可选大模型 Top 5-10 多空质疑通过并写入不可变证伪规则。\n" +
				"风控与退场：港股严格按真实 lot_size 向下取整（哪怕 1 手超 1% 风险也直接弃单，规避大面值碎股超仓）；美股净值 <$25k 强制保护性预留 T+0 硬止损额度；富途模拟盘由侧车按 1m 闭合 K 线主动盯盘止损。\n" +
				"避坑重点：禁止与现有反手仓位冲突；审批 TTL 超 5 分钟或滑点 >1% 自动撤单。",
			EVRule:           "分市场 ADX 趋势定仓上限 + 港美股共享购买力按即时汇率折算校验",
			SGRule:           "Top 5-10 AI 多空辩论证伪规则冻结 + 5m/30m/1d 三周期顺势共振",
			MMRule:           "futu_sim 独立净值 <=1%；港股整手硬截断；美股 <$25k 限制 5 日 <=3 次 PDT",
			STTPRule:         "固定止损 + 盈利 >=2% 启动 ADX 弹性止盈(3.5%宽/1.8%紧) + 10 日超时",
			ValidationStatus: "离线 yfinance Walk-Forward + +-15% 参数高原已验证原型",
		},
		{
			ID:         "MultiTFResonanceBreakout",
			Name:       "四市场通用 · 多周期共振放量突破",
			Markets:    []market.Market{market.MarketCN, market.MarketHK, market.MarketUS, market.MarketCrypto},
			Style:      "高胜率多周期结构突破",
			RiskLevel:  "平衡",
			Timeframes: "1m -> 5m / 30m / 1d",
			Summary:    "纯 Go 引擎直接对 1m 内存环形 K 线合成 5m/30m/1d 结构，要求大周期多头对齐且 5m 成交量较近 5 根均值放大 1.25 倍以上突破 EMA9。",
			DetailGuide: "适用行情：四市场早盘/盘中突发利好或重要支撑位放量启动。\n" +
				"核心入场：1) 30m 最新收盘 >= EMA21 且 1d 未破前低（排除利好兑现反手砸盘）；2) 5m 放量 >= 1.25x 均量突破 EMA9。\n" +
				"风控与退场：按当前账户净值的 0.5%-1% 计算 ATR 止损仓位；审批单有效期 5 分钟，现价偏离意图参考价超过 1.0% 拒绝成交。",
			EVRule:           "分市场独立新鲜度(90s/30s) + ADX 趋势分档控仓",
			SGRule:           "30m/1d 大周期不破 + 5m >=1.25x 放量突破 EMA9",
			MMRule:           "多币种账户隔离，单笔风险 = min(1%净值, 可用现金)，护栏按市场自动路由",
			STTPRule:         "建议止损 = 现价 - 2x ATR；配合 3 日止损后亏损冷却期防接飞刀",
			ValidationStatus: "全市场内置标准基线策略（Phase 2/3 核心）",
		},
		{
			ID:         "AICatalystPullbackAlpha",
			Name:       "AI 催化质疑 · 缩量回踩低吸",
			Markets:    []market.Market{market.MarketCN, market.MarketHK, market.MarketUS},
			Style:      "事件驱动 + 缩量低吸",
			RiskLevel:  "稳健",
			Timeframes: "5m / 30m / 1d",
			Summary:    "专治“利好高开回落”陷阱：先由大模型对当日 Top 5-10 催化标的做空头质疑并冻结证伪条件，仅在 5m 缩量回踩 EMA21 不破时低吸。",
			DetailGuide: "适用行情：财报、政策或行业重大催化公布后，市场首波情绪冲高回落但中期逻辑未破。\n" +
				"核心入场：必须满足 Forward 冻结信号 + 5m 成交量萎缩至近期均量 95% 以下且收盘守住 EMA21。\n" +
				"风控与退场：一旦跌破 AI 冻结时记录的量化证伪价或 2x ATR 止损位无条件止损，并将该信息源 1/5/20 日超额胜率计入排行榜用于优胜劣汰。",
			EVRule:           "仅在板块拥挤度 < 96% 分位允许低吸，>=99% 强制减仓",
			SGRule:           "AI 多空质疑冻结 + 5m 缩量(<=0.95x均量)回踩 EMA21 企稳",
			MMRule:           "单笔风险 <= 0.8% 账户净值，分仓降低单事件误判冲击",
			STTPRule:         "证伪条件硬止损 + 10 日未脱离成本区(+1.5%)自动离场",
			ValidationStatus: "Forward-Only 实盘前瞻胜率追踪（严禁回溯污染）",
		},
		{
			ID:         "CryptoElasticTrendV2",
			Name:       "加密 24×7 弹性趋势追踪 (OKX)",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "全天候动量 + 费率感知追踪",
			RiskLevel:  "进取",
			Timeframes: "5m / 30m / 1d",
			Summary:    "面向 OKX 7×24 小时交易，30 秒加密行情新鲜度守护 + 单边 10bps 费率扣减模型 + 趋势自适应追踪止盈，适配 Freqtrade 侧车执行。",
			DetailGuide: "适用行情：BTC/ETH/主流山寨趋势行情与资金费率/OI 共振启动期。\n" +
				"核心入场：30s 内鲜活 Tick + 30m ADX >= 25 趋势确立 + 5m EMA9 上穿 EMA21。\n" +
				"风控与退场：波动率 >= 4.5% 触发极端插针保护将仓位上限降为 0%；连续 3 笔止损或单日回撤 >= 2.5% 触发日终大模型错题复盘。",
			EVRule:           "30s 新鲜度硬隔离 + 高波动插针 >=4.5% 降仓至 0%",
			SGRule:           "5m/30m 趋势共振 + 资金面/OI/Taker 净流入配合",
			MMRule:           "okx_paper 独立 USDT 账户定仓 <=1%，计入双边 10bps 费率",
			STTPRule:         "弹性移动止盈(强趋势 3.5% / 震荡 1.8%) + 连续止损复盘告警",
			ValidationStatus: "Freqtrade Sidecar + Go 围栏双轨运行",
		},
	}
}

func defaultStrategyForMarket(mkt market.Market) string {
	switch mkt {
	case market.MarketCN:
		return "CNFlowRotationTPlus1"
	case market.MarketHK, market.MarketUS:
		return "HKUSAdxMomentumSwing"
	case market.MarketCrypto:
		return "CryptoElasticTrendV2"
	default:
		return "MultiTFResonanceBreakout"
	}
}

func findStrategySpec(id string) (MarketStrategySpec, bool) {
	want := strings.TrimSpace(id)
	for _, s := range MarketStrategyCatalog() {
		if strings.EqualFold(s.ID, want) {
			return s, true
		}
	}
	return MarketStrategySpec{}, false
}

func strategySupportsMarket(spec MarketStrategySpec, mkt market.Market) bool {
	for _, m := range spec.Markets {
		if m == mkt {
			return true
		}
	}
	return false
}

func (g *Gateway) loadPersistedStrategies(ctx context.Context) map[market.Market]string {
	out := map[market.Market]string{
		market.MarketCN:     defaultStrategyForMarket(market.MarketCN),
		market.MarketHK:     defaultStrategyForMarket(market.MarketHK),
		market.MarketUS:     defaultStrategyForMarket(market.MarketUS),
		market.MarketCrypto: defaultStrategyForMarket(market.MarketCrypto),
	}
	g.mu.RLock()
	for k, v := range g.activeStrategies {
		if v != "" {
			out[k] = v
		}
	}
	g.mu.RUnlock()

	if g.service != nil && g.service.st != nil {
		if raw, err := g.service.st.GetSetting(ctx, settingKeyMarketStrategies); err == nil && strings.TrimSpace(raw) != "" {
			var persisted map[string]string
			if json.Unmarshal([]byte(raw), &persisted) == nil {
				for k, v := range persisted {
					if m, err := market.ParseMarket(k); err == nil && strings.TrimSpace(v) != "" {
						out[m] = v
					}
				}
			}
		}
	}
	return out
}

// SetMarketStrategy activates a strategy template for a specific market and persists it when writable.
func (g *Gateway) SetMarketStrategy(ctx context.Context, rawMarket, strategyID string) (MarketStrategyState, error) {
	mkt, err := market.ParseMarket(rawMarket)
	if err != nil {
		return MarketStrategyState{}, err
	}
	spec, ok := findStrategySpec(strategyID)
	if !ok {
		return MarketStrategyState{}, fmt.Errorf("unknown strategy %q", strategyID)
	}
	if !strategySupportsMarket(spec, mkt) {
		return MarketStrategyState{}, fmt.Errorf("strategy %q does not support market %s", spec.ID, mkt)
	}

	cur := g.loadPersistedStrategies(ctx)
	cur[mkt] = spec.ID

	g.mu.Lock()
	if g.activeStrategies == nil {
		g.activeStrategies = make(map[market.Market]string)
	}
	for k, v := range cur {
		g.activeStrategies[k] = v
	}
	g.mu.Unlock()

	if g.service != nil && g.service.st != nil && !g.service.st.IsReadOnly() {
		rawMap := make(map[string]string, len(cur))
		for k, v := range cur {
			rawMap[string(k)] = v
		}
		if b, merr := json.Marshal(rawMap); merr == nil {
			if serr := g.service.st.SetSetting(ctx, settingKeyMarketStrategies, string(b)); serr != nil {
				return MarketStrategyState{}, serr
			}
		}
	}
	if g.ledger != nil {
		_, _ = g.ledger.AppendAudit(ctx, "strategy_switched", "quant-gateway", map[string]string{
			"market":      string(mkt),
			"strategy_id": spec.ID,
		})
	}
	states := g.ListMarketStrategyStates(ctx, string(mkt))
	if len(states) > 0 {
		return states[0], nil
	}
	return MarketStrategyState{Market: mkt, ActiveStrategyID: spec.ID}, nil
}

// ListMarketStrategyStates returns live active strategy IDs and orthogonal parameters for each market.
func (g *Gateway) ListMarketStrategyStates(ctx context.Context, filterMarket string) []MarketStrategyState {
	active := g.loadPersistedStrategies(ctx)
	markets := market.AllMarkets()
	if strings.TrimSpace(filterMarket) != "" && !strings.EqualFold(strings.TrimSpace(filterMarket), "ALL") {
		if m, err := market.ParseMarket(filterMarket); err == nil {
			markets = []market.Market{m}
		}
	}

	g.mu.RLock()
	exitCfg := g.exitCfg
	out := make([]MarketStrategyState, 0, len(markets))
	for _, m := range markets {
		reg, ok := g.marketRegimes[m]
		if !ok {
			reg = EvaluateMarketRegime(m, 22.0, 1.5)
		}
		out = append(out, MarketStrategyState{
			Market:           m,
			ActiveStrategyID: active[m],
			Regime:           reg,
			ExitCfg:          exitCfg,
			CrowdingStopPct:  96.0,
			CrowdingTrimPct:  99.0,
		})
	}
	g.mu.RUnlock()
	return out
}
