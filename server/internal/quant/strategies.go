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

// MarketStrategyState exposes concurrent active strategies and orthogonal EV/ST-TP parameters per market.
type MarketStrategyState struct {
	Market            market.Market  `json:"market"`
	ActiveStrategyID  string         `json:"active_strategy_id"`
	ActiveStrategyIDs []string       `json:"active_strategy_ids"`
	Regime            RegimeExposure `json:"regime"`
	ExitCfg           ExitConfig     `json:"exit_cfg"`
	CrowdingStopPct   float64        `json:"crowding_stop_pct"`
	CrowdingTrimPct   float64        `json:"crowding_trim_pct"`
}

// MarketStrategyCatalog returns 14 curated orthogonal strategy templates covering CN, HK, US, and CRYPTO.
func MarketStrategyCatalog() []MarketStrategySpec {
	return []MarketStrategySpec{
		// --- CN (A-shares) ---
		{
			ID:         "CNFlowRotationTPlus1",
			Name:       "A 股主力资金轮动 · T+1 波段",
			Markets:    []market.Market{market.MarketCN},
			Style:      "资金流共振",
			RiskLevel:  "稳健",
			Timeframes: "5m / 30m / 日线",
			Summary:    "结合 ETF 申赎/政策催化异动，在大盘 ADX 中性以上筛选 30m 多头且 5m 缩量回踩 EMA21 的标的，严守 T+1 与涨跌停拦截。",
			DetailGuide: "适用行情：A 股结构性慢牛与主流板块轮动期（ADX >= 18）。\n" +
				"核心逻辑：一手公告/ETF 净申购催化 -> 30m 保持多头结构且 5m 缩量回踩 EMA21 企稳（共振 >= 70 分）。\n" +
				"风控纪律：按 100 股整手向下取整且单笔风险 <= 1%；买入当日严禁 T+0，次日起由 2x ATR + ADX 弹性移动止盈保护。",
			EVRule:           "ADX>=25 上限100%；18~25 上限60%；<18 限30%；高波动>=4.5% 清零",
			SGRule:           "ETF/北向资金异动 + 30m多头未破 + 5m缩量回踩EMA21",
			MMRule:           "cn_shadow 独立定仓<=1%；100股整手；T+1与涨跌停拒单",
			STTPRule:         "2x ATR 硬止损 + ADX弹性追踪(1.8%/3.5%) + 10日滞涨离场 + 3日冷却",
			ValidationStatus: "BaoStock 2年+ Walk-Forward 待检 / 影子盘主策略",
		},
		{
			ID:         "CNETFMomentumRotation",
			Name:       "A 股宽基与行业 ETF 动量轮动",
			Markets:    []market.Market{market.MarketCN},
			Style:      "指数动量",
			RiskLevel:  "稳健",
			Timeframes: "30m / 日线",
			Summary:    "跟踪沪深300/科创50/中证500/核心行业 ETF 的 20 日动量斜率与净申购流向，剔除高拥挤度板块并只做强势右侧轮动。",
			DetailGuide: "适用行情：指数分化、风格大小盘切换清晰的阶段。\n" +
				"核心逻辑：免印花税低摩擦优势下，每周/日频筛选动量排名前 2 且 ETF 份额呈净申购的品种，跌破 20 日动量线轮出。\n" +
				"风控纪律：回避板块拥挤度 >= 96% 分位接盘，总仓位跟随大盘 ADX 动态缩容。",
			EVRule:           "宽基 ADX<18 自动切入低仓位防御，保留现金等待切换",
			SGRule:           "20日动量斜率前二 + 官方份额净申购正流入",
			MMRule:           "单ETF风险<=0.8%，组合分散至非高度相关宽基/行业",
			STTPRule:         "动量跌出前50%或破30m EMA21 换仓离场",
			ValidationStatus: "BaoStock ETF历史对齐基线验证",
		},
		{
			ID:         "CNLimitPullbackRebound",
			Name:       "A 股强势股首阴缩量反包",
			Markets:    []market.Market{market.MarketCN},
			Style:      "短线回调低吸",
			RiskLevel:  "进取",
			Timeframes: "5m / 30m",
			Summary:    "捕捉主线高标首波拉升后首次分歧回踩（未跌停且量能萎缩至前日一半以下）的二次买点，次日冲高不封板即弹性兑现。",
			DetailGuide: "适用行情：高风偏主线题材活跃期（市场总成交充沛、无连续跌停潮）。\n" +
				"核心逻辑：规避涨停板排单滑点，专等首阴尾盘/次日早盘 5m 止跌放量转折确认后再低吸。\n" +
				"风控纪律：若跌破首阴实体低点无条件止损并触发 3 天冷静期；严格避开一字跌停无流动性标的。",
			EVRule:           "仅允许 BULL_TREND/NEUTRAL 状态开启，WEAK_CHOP 自动休眠",
			SGRule:           "主线强势股首阴缩量 <=0.6x 均量 + 5m止跌转强",
			MMRule:           "单笔风险收紧至 <=0.6% 净值，涨跌停价硬拦截",
			STTPRule:         "次日反抽滞涨即走，破首阴低点 100% 硬止损 + 3日冷却",
			ValidationStatus: "影子盘高弹性观察策略（需严格板块拥挤度配合）",
		},
		// --- HK & US ---
		{
			ID:         "HKUSAdxMomentumSwing",
			Name:       "港美股 ADX 趋势动量波段",
			Markets:    []market.Market{market.MarketHK, market.MarketUS},
			Style:      "趋势动量",
			RiskLevel:  "平衡",
			Timeframes: "5m / 30m / 1d",
			Summary:    "依托 SEC/港交所催化与 30m ADX>=25 筛选真突破，自动适配港股整手(LotSize)+0.1%印花税与美股 <$25k PDT 保护。",
			DetailGuide: "适用行情：科技龙头、财报突破或重大回购推动的流畅波段。\n" +
				"核心逻辑：大周期多头对齐 + ADX>=25 确认趋势硬度 + 5m 放量站上 EMA9 跟进。\n" +
				"风控纪律：港股单手风险超 1% 直接弃单；美股预留 PDT 硬止损次数；富途模拟盘由 1m 闭合 K 线主动盯盘止损。",
			EVRule:           "分市场 ADX 趋势定仓上限 + 港美股共享购买力按汇率折算校验",
			SGRule:           "30m ADX>=25 + 5m/30m/1d 三周期多头共振 >= 70",
			MMRule:           "futu_sim 独立净值<=1%；港股整手；美股 5日 <=3次 PDT",
			STTPRule:         "固定止损 + 盈利>=2% 启用 ADX 弹性止盈(3.5%宽/1.8%紧)",
			ValidationStatus: "yfinance Walk-Forward + +-15% 参数高原原型",
		},
		{
			ID:         "HKSouthboundCCASSFollow",
			Name:       "港股南向资金 + CCASS 机构共振",
			Markets:    []market.Market{market.MarketHK},
			Style:      "筹码跟随",
			RiskLevel:  "稳健",
			Timeframes: "30m / 日线",
			Summary:    "联动资金面港股通净买入榜与 CCASS 连续 5 日增持席位变动，等日线/30m 结构走稳后右侧顺势建仓，屏蔽纯题材庄股。",
			DetailGuide: "适用行情：港股核心权重与央国企红利/恒科蓝筹资金持续南下增配阶段。\n" +
				"核心逻辑：只选日均成交额充沛且 CCASS 存管集中度正向提升的标的，配合 30m EMA 多头排列入场。\n" +
				"风控纪律：严格扣除 0.13% 港股双边交易费与印花税成本；单手超 1% 预算自动放弃，防止高价港股仓位失控。",
			EVRule:           "港股市场新鲜度 90s + 大盘 ADX 分档仓位过滤",
			SGRule:           "CCASS 机构连续净增持 + 30m EMA9>=EMA21 共振",
			MMRule:           "严格按真实 LotSize 向下取整，扣减 0.1% 印花税净值成本",
			STTPRule:         "2x ATR 硬止损 + 10 日滞涨离场，回避长时间流动性阴跌",
			ValidationStatus: "CCASS T+2 数据口径校验 + 富途模拟盘适配",
		},
		{
			ID:         "HKEarningsGapFollow",
			Name:       "港股业绩超预期跳空延续",
			Markets:    []market.Market{market.MarketHK},
			Style:      "事件动量",
			RiskLevel:  "平衡",
			Timeframes: "5m / 30m / 1d",
			Summary:    "针对港股通标的盘后/盘前公告业绩超预期或大幅回购引发的跳空高开，在开盘后 30 分钟不回补缺口且 5m 放量突破早盘高点时介入。",
			DetailGuide: "适用行情：港股财报季、盈喜公告与核心互联网龙头回购季。\n" +
				"核心逻辑：AI 多空质疑先排查“利好兑现/指引下调”地雷，仅对高置信且未补缺口标的追踪日内二波突破。\n" +
				"风控纪律：滑点容忍 <=1.0%，审批超 5 分钟自动失效；破早盘开盘低点硬止损。",
			EVRule:           "板块拥挤度 < 96% 才允许顺跳空介入",
			SGRule:           "一手公告催化 + 30m 未破跳空下沿 + 5m 放量突破",
			MMRule:           "futu_sim <=1% 风险 + 整手检查，模拟盘 1m K线主动盯止损",
			STTPRule:         "缺口下沿硬止损 + ADX 弹性追踪止盈",
			ValidationStatus: "Forward AI 冻结追踪 + 模拟盘联调",
		},
		{
			ID:         "USPostEarningsDriftPEAD",
			Name:       "美股财报后漂移 (PEAD) 波段",
			Markets:    []market.Market{market.MarketUS},
			Style:      "财报漂移",
			RiskLevel:  "平衡",
			Timeframes: "30m / 日线",
			Summary:    "利用美股经典 PEAD 效应，围绕 SEC 8-K/10-Q 业绩超预期标的持有 5–20 个交易日，天然绕开 <$25k 账户 日内 PDT 次数限制。",
			DetailGuide: "适用行情：美股四季报财报发布后机构持续调高盈利预测的中期漂移窗口。\n" +
				"核心逻辑：财报超预期 -> AI 冻结看多主线与证伪指引 -> 避开首日高波动追高，待 30m 均线支撑确立后波段持有 5~20 天。\n" +
				"风控纪律：隔夜持仓天然不消耗 5 日 3 次 PDT 额度，但仍预留至少 1 次日内硬止损兜底，防范黑天鹅暴跌。",
			EVRule:           "美东 DST 时区精确校验；VIX/波动率 >=4.5% 自动冻结新单",
			SGRule:           "SEC/Finnhub 财报催化冻结 + 30m 多头支撑确认",
			MMRule:           "波段持有 5~20 日天然节流 PDT；单笔止损 <=1% 净值",
			STTPRule:         "2x ATR 硬止损 + 3.5% 宽幅弹性止盈追踪完整漂移周期",
			ValidationStatus: "经典学术因子 + Forward-Only 5d/20d 追踪验证",
		},
		{
			ID:         "USVolSqueezeBreakout",
			Name:       "美股波动率挤压突破 (Squeeze)",
			Markets:    []market.Market{market.MarketUS},
			Style:      "低波转高波",
			RiskLevel:  "平衡",
			Timeframes: "5m / 30m / 1d",
			Summary:    "筛选经历连续缩量横盘窄幅震荡后 ATR 收窄至历史低位、随后放量站上 30m 布林上轨/EMA21 的美股大市值突破标的。",
			DetailGuide: "适用行情：美股指数休整后的方向选择窗口，止损紧凑因此盈亏比极高。\n" +
				"核心逻辑：极窄止损空间（低 ATR）配合 1% 风险定仓模型可安全拿到足额趋势头寸，避免追在高 ATR 末期被来回洗盘。\n" +
				"风控纪律：若突破后 10 日涨幅不足 1.5% 自动触发 STALE_TIMEOUT 释放资金。",
			EVRule:           "高波动停买保护，专抓低波蓄势启动初期",
			SGRule:           "30m 低 ATR 压缩 + 5m >=1.25x 放量突破 EMA9",
			MMRule:           "futu_sim <=1% 风险 + 美股 PDT 保护计数器",
			STTPRule:         "窄幅 2x ATR 止损 + 10 日滞涨超时淘汰",
			ValidationStatus: "quant-lab Walk-Forward 正期望候选策略",
		},
		{
			ID:         "USMeanReversionOversold",
			Name:       "美股指数/蓝筹超卖均值回归",
			Markets:    []market.Market{market.MarketUS},
			Style:      "逆势均值回归",
			RiskLevel:  "进取",
			Timeframes: "30m / 日线",
			Summary:    "仅针对 SPY/QQQ 及超大市值盈利蓝筹，在非宏观崩溃期连续急跌触发短期极度超卖且量能衰减时分批博弈均值修复。",
			DetailGuide: "适用行情：无系统性信用危机的技术性踩踏回调（大盘长期均线未破）。\n" +
				"核心逻辑：只选指数/万亿级蓝筹防止个股基本面爆雷，严格等 5m 止跌缩量结构出现再试仓。\n" +
				"风控纪律：若触发固定硬止损立刻离场并锁入 3 天亏损冷却期，严禁逆势无限补仓摊低成本。",
			EVRule:           "波动率>=4.5% 强制关闭逆势策略防止接飞刀",
			SGRule:           "仅限高流动性白名单蓝筹/ETF + 5m止跌背离结构",
			MMRule:           "风险预算折半 <=0.5% 净值；亏损冷却期 3 天禁复买",
			STTPRule:         "反抽触及 30m EMA21 即止盈 + 固定止损不扛单",
			ValidationStatus: "KHunter 冷却期与仓位上限护栏验证版",
		},
		// --- Multi-Market ---
		{
			ID:         "MultiTFResonanceBreakout",
			Name:       "四市场通用 · 多周期共振放量突破",
			Markets:    []market.Market{market.MarketCN, market.MarketHK, market.MarketUS, market.MarketCrypto},
			Style:      "多周期突破",
			RiskLevel:  "平衡",
			Timeframes: "1m -> 5m / 30m / 1d",
			Summary:    "纯 Go 引擎对内存环形 K 线合成 5m/30m/1d 结构，要求大周期多头对齐且 5m 放量 1.25 倍以上突破 EMA9。",
			DetailGuide: "适用行情：四市场盘中突发催化或关键压力位放量突破。\n" +
				"核心逻辑：30m 收盘 >= EMA21 且日线未破前低（排除利好兑现砸盘）+ 5m 放量 >= 1.25x 均量突破 EMA9。\n" +
				"风控纪律：按所属账户净值 0.5%–1% ATR 定仓；审批 5 分钟 TTL，滑点超 1% 自动拒单。",
			EVRule:           "分市场独立新鲜度(90s/30s) + ADX 趋势分档控仓",
			SGRule:           "30m/1d 大周期不破 + 5m >=1.25x 放量突破 EMA9",
			MMRule:           "多币种账户隔离，按市场自动路由 T+1/整手/PDT",
			STTPRule:         "建议止损 = 现价 - 2x ATR + 3日冷却期",
			ValidationStatus: "全市场内置标准基线策略（Phase 2/3 核心）",
		},
		{
			ID:         "AICatalystPullbackAlpha",
			Name:       "AI 催化质疑 · 缩量回踩低吸",
			Markets:    []market.Market{market.MarketCN, market.MarketHK, market.MarketUS},
			Style:      "事件低吸",
			RiskLevel:  "稳健",
			Timeframes: "5m / 30m / 1d",
			Summary:    "先由大模型对当日 Top 5-10 催化做空头质疑并冻结证伪条件，仅在 5m 缩量回踩 EMA21 企稳时低吸，专治“高开砸盘”。",
			DetailGuide: "适用行情：财报或政策重大催化公布后冲高回落、但核心逻辑未证伪阶段。\n" +
				"核心逻辑：要求既有不可变 Forward 冻结信号，又满足 5m 缩量 <= 0.95x 均量回踩 EMA21 不破。\n" +
				"风控纪律：跌破证伪价无条件止损，信源真实 1/5/20 日胜率写入排行榜优胜劣汰。",
			EVRule:           "板块拥挤度 < 96% 允许低吸，>=99% 强制减仓",
			SGRule:           "AI 多空质疑冻结 + 5m 缩量回踩 EMA21 企稳",
			MMRule:           "单笔风险 <= 0.8% 账户净值",
			STTPRule:         "证伪条件硬止损 + 10 日滞涨离场",
			ValidationStatus: "Forward-Only 实盘前瞻胜率追踪（零回溯污染）",
		},
		// --- CRYPTO ---
		{
			ID:         "CryptoElasticTrendV2",
			Name:       "加密 24×7 弹性趋势追踪 (OKX/币安)",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "全天候动量",
			RiskLevel:  "进取",
			Timeframes: "5m / 30m / 1d",
			Summary:    "30 秒行情新鲜度硬守卫 + 10bps 费率扣减 + 趋势自适应追踪止盈，同时适配 OKX 与非受限区币安 Freqtrade 侧车。",
			DetailGuide: "适用行情：BTC/ETH/SOL 等主流币趋势启动与多周期趋势共振期。\n" +
				"核心逻辑：30s 鲜活行情 + 30m ADX>=25 趋势确立 + 5m EMA9 上穿 EMA21 放量确认。\n" +
				"风控纪律：波动率 >=4.5% 极端插针保护将仓位压至 0%；连亏 3 笔或单日回撤 >=2.5% 触发错题复盘。",
			EVRule:           "30s 新鲜度硬隔离 + 高波动 >=4.5% 降仓至 0%",
			SGRule:           "5m/30m 趋势共振 + Taker 主动净买入正向确认",
			MMRule:           "okx_paper 独立 USDT 定仓<=1%，计入双边 10bps 费率",
			STTPRule:         "弹性移动止盈(强趋势 3.5% / 震荡 1.8%) + 连续止损复盘",
			ValidationStatus: "Freqtrade Sidecar + Go 围栏双轨运行",
		},
		{
			ID:         "CryptoFundingSqueezeWatch",
			Name:       "加密资金费率与 OI 轧空反转",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "资金费率轧空",
			RiskLevel:  "进取",
			Timeframes: "5m / 30m",
			Summary:    "联动全网资金面模块捕捉合约持仓量(OI)暴涨同时资金费率极端负值、叠加现货主动买盘骤增时的空头回补踩踏波段。",
			DetailGuide: "适用行情：极端情绪单边杀跌后空头拥挤、资金费率深度贴水但现货底部承接放量。\n" +
				"核心逻辑：仅当现货 CVD/Taker 净流转正且 5m 站上 EMA9 时顺势切入轧空段，不做无信号左侧盲抄。\n" +
				"风控纪律：杠杆封顶 1x–2x（默认现货或低倍逐仓），严禁扛单等待清算。",
			EVRule:           "30s 加密新鲜度守护 + 仅逐仓隔离防连环爆仓",
			SGRule:           "极端负费率 + OI高位 + 5m 现货主动买盘突破",
			MMRule:           "单笔硬止损 <= 0.75% 账户净值",
			STTPRule:         "急拉后费率回归正常或跌破 5m EMA9 快速落袋",
			ValidationStatus: "联动 Capital Crypto 模块信号（Dry-Run 观察）",
		},
		{
			ID:         "CryptoGridRangeNeutral",
			Name:       "加密震荡期中性区间低吸",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "震荡区间",
			RiskLevel:  "稳健",
			Timeframes: "30m / 1d",
			Summary:    "专门用于在 Crypto 大盘处于 WEAK_CHOP（ADX < 18）横盘期替代趋势策略，围绕 30m 箱体下沿做低频高赔率波段。",
			DetailGuide: "适用行情：单边趋势熄火后的宽幅箱体震荡期（ADX < 18 且无极端波动）。\n" +
				"核心逻辑：与趋势策略形成互补——当趋势策略因 ADX<18 自动收缩仓位时，本策略用小风险预算捕捉区间均值利润。\n" +
				"风控纪律：一旦箱体被放量向下击穿超过 2x ATR 立即全部清仓停手，不把短线网格扛成深套长期单。",
			EVRule:           "专用于 ADX < 18 震荡期，仓位总上限严格锁定 30%",
			SGRule:           "ADX<18 + 回踩 30m 区间下沿企稳 + 量能无破位放大",
			MMRule:           "单笔风险 <= 0.5% USDT 净值",
			STTPRule:         "区间中上沿止盈；有效跌破箱体下沿 2x ATR 立即硬止损",
			ValidationStatus: "与趋势策略正交互补（全天候防震荡磨损）",
		},
	}
}

func defaultStrategiesForMarket(mkt market.Market) []string {
	switch mkt {
	case market.MarketCN:
		return []string{"CNFlowRotationTPlus1", "MultiTFResonanceBreakout"}
	case market.MarketHK:
		return []string{"HKUSAdxMomentumSwing", "HKSouthboundCCASSFollow"}
	case market.MarketUS:
		return []string{"HKUSAdxMomentumSwing", "USPostEarningsDriftPEAD"}
	case market.MarketCrypto:
		return []string{"CryptoElasticTrendV2"}
	default:
		return []string{"MultiTFResonanceBreakout"}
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

func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		trimmed := strings.TrimSpace(v)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	return out
}

func (g *Gateway) loadPersistedStrategies(ctx context.Context) map[market.Market][]string {
	out := map[market.Market][]string{
		market.MarketCN:     defaultStrategiesForMarket(market.MarketCN),
		market.MarketHK:     defaultStrategiesForMarket(market.MarketHK),
		market.MarketUS:     defaultStrategiesForMarket(market.MarketUS),
		market.MarketCrypto: defaultStrategiesForMarket(market.MarketCrypto),
	}
	g.mu.RLock()
	for k, v := range g.activeStrategies {
		if v != nil {
			out[k] = append([]string(nil), v...)
		}
	}
	g.mu.RUnlock()

	if g.service != nil && g.service.st != nil {
		if raw, err := g.service.st.GetSetting(ctx, settingKeyMarketStrategies); err == nil && strings.TrimSpace(raw) != "" {
			var multi map[string][]string
			if json.Unmarshal([]byte(raw), &multi) == nil && len(multi) > 0 {
				for k, list := range multi {
					if m, err := market.ParseMarket(k); err == nil {
						out[m] = dedupeStrings(list)
					}
				}
				return out
			}
			// Legacy single-ID fallback
			var legacy map[string]string
			if json.Unmarshal([]byte(raw), &legacy) == nil {
				for k, v := range legacy {
					if m, err := market.ParseMarket(k); err == nil && strings.TrimSpace(v) != "" {
						out[m] = []string{strings.TrimSpace(v)}
					}
				}
			}
		}
	}
	return out
}

func (g *Gateway) persistStrategies(ctx context.Context, cur map[market.Market][]string) error {
	g.mu.Lock()
	if g.activeStrategies == nil {
		g.activeStrategies = make(map[market.Market][]string)
	}
	for k, v := range cur {
		g.activeStrategies[k] = append([]string(nil), v...)
	}
	g.mu.Unlock()

	if g.service != nil && g.service.st != nil && !g.service.st.IsReadOnly() {
		rawMap := make(map[string][]string, len(cur))
		for k, v := range cur {
			rawMap[string(k)] = append([]string(nil), v...)
		}
		b, err := json.Marshal(rawMap)
		if err != nil {
			return err
		}
		if err := g.service.st.SetSetting(ctx, settingKeyMarketStrategies, string(b)); err != nil {
			return err
		}
	}
	return nil
}

// SetMarketStrategies replaces the concurrent active strategy list for rawMarket and persists it.
func (g *Gateway) SetMarketStrategies(ctx context.Context, rawMarket string, strategyIDs []string) (MarketStrategyState, error) {
	mkt, err := market.ParseMarket(rawMarket)
	if err != nil {
		return MarketStrategyState{}, err
	}
	cleanIDs := make([]string, 0, len(strategyIDs))
	for _, rawID := range strategyIDs {
		spec, ok := findStrategySpec(rawID)
		if !ok {
			return MarketStrategyState{}, fmt.Errorf("unknown strategy %q", rawID)
		}
		if !strategySupportsMarket(spec, mkt) {
			return MarketStrategyState{}, fmt.Errorf("strategy %q does not support market %s", spec.ID, mkt)
		}
		cleanIDs = append(cleanIDs, spec.ID)
	}
	cleanIDs = dedupeStrings(cleanIDs)

	cur := g.loadPersistedStrategies(ctx)
	cur[mkt] = cleanIDs
	if err := g.persistStrategies(ctx, cur); err != nil {
		return MarketStrategyState{}, err
	}
	if g.ledger != nil {
		_, _ = g.ledger.AppendAudit(ctx, "strategies_updated", "quant-gateway", map[string]any{
			"market":       string(mkt),
			"strategy_ids": cleanIDs,
		})
	}
	states := g.ListMarketStrategyStates(ctx, string(mkt))
	if len(states) > 0 {
		return states[0], nil
	}
	return MarketStrategyState{Market: mkt, ActiveStrategyIDs: cleanIDs}, nil
}

// SetMarketStrategy sets a single active strategy for backward compatibility.
func (g *Gateway) SetMarketStrategy(ctx context.Context, rawMarket, strategyID string) (MarketStrategyState, error) {
	return g.SetMarketStrategies(ctx, rawMarket, []string{strategyID})
}

// ToggleMarketStrategy enables or disables one strategy concurrently inside a market's active strategy pool.
func (g *Gateway) ToggleMarketStrategy(ctx context.Context, rawMarket, strategyID string, enabled bool) (MarketStrategyState, error) {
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
	next := make([]string, 0, len(cur[mkt])+1)
	for _, existing := range cur[mkt] {
		if !strings.EqualFold(existing, spec.ID) {
			next = append(next, existing)
		}
	}
	if enabled {
		next = append(next, spec.ID)
	}
	return g.SetMarketStrategies(ctx, string(mkt), next)
}

// ListMarketStrategyStates returns live concurrent active strategies and orthogonal parameters per market.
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
		ids := append([]string(nil), active[m]...)
		firstID := ""
		if len(ids) > 0 {
			firstID = ids[0]
		}
		out = append(out, MarketStrategyState{
			Market:            m,
			ActiveStrategyID:  firstID,
			ActiveStrategyIDs: ids,
			Regime:            reg,
			ExitCfg:           exitCfg,
			CrowdingStopPct:   96.0,
			CrowdingTrimPct:   99.0,
		})
	}
	g.mu.RUnlock()
	return out
}
