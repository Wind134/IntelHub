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

// MarketStrategyCatalog returns 18 curated orthogonal strategy templates covering CN, HK, US, and CRYPTO.
func MarketStrategyCatalog() []MarketStrategySpec {
	return []MarketStrategySpec{
		// --- CN (A-shares) ---
		{
			ID:         "CNFlowRotationTPlus1",
			Name:       "A 股主力资金轮动 · T+1 波段",
			Markets:    []market.Market{market.MarketCN},
			Style:      "资金流跟随",
			RiskLevel:  "稳健",
			Timeframes: "5m / 30m / 日线",
			Summary:    "结合 ETF 申赎与政策消息异动，在大盘行情平稳时挑选 30 分钟趋势向上、5 分钟缩量回踩均线企稳的标的，严守 T+1 与涨跌停规则。",
			DetailGuide: "适用行情：A 股结构性慢牛与主流板块轮动期。\n" +
				"核心思路：有公告或 ETF 净申购消息催化，且 30 分钟趋势向上、5 分钟缩量回踩 EMA21 企稳（信号评分 >= 70 分）。\n" +
				"风险控制：按 100 股整手买入，单笔最多亏损不超过总资金 1%；买入当日不卖出，次日起由移动止盈和止损保护。",
			EVRule:           "趋势强时最多满仓；震荡时限 60%；弱势限 30%；剧烈波动时暂停买入",
			SGRule:           "ETF/北向资金异动 + 30 分钟趋势向上 + 5 分钟缩量回踩均线",
			MMRule:           "A 股模拟账户独立计算，单笔风险 <=1%；按 100 股整手下单；遵守 T+1 与涨跌停限制",
			STTPRule:         "自动止损（约 2 倍波动幅度）+ 趋势跟踪止盈 + 10 日滞涨离场 + 亏损后休息 3 天",
			ValidationStatus: "历史回测待完成，当前作为 A 股模拟账户主力策略运行",
		},
		{
			ID:         "CNETFMomentumRotation",
			Name:       "A 股宽基与行业 ETF 动量轮动",
			Markets:    []market.Market{market.MarketCN},
			Style:      "指数动量",
			RiskLevel:  "稳健",
			Timeframes: "30m / 日线",
			Summary:    "跟踪沪深300、科创50、中证500 和核心行业 ETF 的近 20 日涨势与资金净申购，避开过热板块，只持有强势品种。",
			DetailGuide: "适用行情：指数分化、大小盘风格切换清晰的阶段。\n" +
				"核心思路：ETF 免印花税、交易成本低；定期挑选涨势排名前 2 且有资金净申购的品种，跌破 20 日趋势线则换出。\n" +
				"风险控制：回避交易过于拥挤的板块，总仓位随大盘强弱自动增减。",
			EVRule:           "宽基指数走弱时自动降仓防守，保留现金等待机会",
			SGRule:           "20 日涨势排名前二 + 官方份额持续净申购",
			MMRule:           "单只 ETF 风险 <=0.8%，分散持有不同方向宽基/行业",
			STTPRule:         "涨势跌出前 50% 或跌破 30 分钟均线时换仓卖出",
			ValidationStatus: "已完成 A 股 ETF 历史数据对齐验证",
		},
		{
			ID:         "ETFRiskParityTrend",
			Name:       "跨资产 ETF 趋势风险平价（稳健主推）",
			Markets:    []market.Market{market.MarketCN},
			Style:      "跨资产分散",
			RiskLevel:  "稳健",
			Timeframes: "日线 / 10 个交易日例行调仓",
			Summary:    "在 A 股、红利低波、纳指、标普、恒生科技、黄金与国债共 12 只场内 ETF 中，只配置处于 60 日趋势线以上的品种，按波动大小均衡分配，剩余自动转入国债避险。",
			DetailGuide: "适用行情：单一市场震荡或下跌、多类资产轮动分化的中长期配置。\n" +
				"核心思路：免印花税、每 10 个交易日检查一次；波动低的品种配得多、波动高的配得少，单只上限 35%，跌破 60 日均线自动切去近期更强的国债 ETF。\n" +
				"风险控制：6 年历史实测回撤远低于单买沪深 300，已内置前瞻模拟持仓跟踪。",
			EVRule:           "仅持有收盘价位于 60 日均线上方的品种，转弱自动切国债避险",
			SGRule:           "跨市场 12 只高流动性场内 ETF 按 20 日波动倒数分配权重",
			MMRule:           "单只权重上限 35%，免印花税，按双边 0.03% 计入调仓成本",
			STTPRule:         "每 10 个交易日例行再平衡，全市场走弱时自动满仓国债防守",
			ValidationStatus: "已完成 6 年历史防泄漏实测（全周期 +67.7%，近 2 年回撤 11.1%）",
		},
		{
			ID:         "ETFDualMomTop2",
			Name:       "跨资产 ETF 双动量精选 Top-2",
			Markets:    []market.Market{market.MarketCN},
			Style:      "跨资产动量",
			RiskLevel:  "平衡",
			Timeframes: "日线 / 10 个交易日例行调仓",
			Summary:    "在 9 只风险 ETF 中按 20 日与 60 日波动调整涨势打分，只持有最强的 2 只趋势向上品种（附前 3 名缓冲减少反复换手），空余仓位自动配置国债 ETF。",
			DetailGuide: "适用行情：美股、黄金、红利或 A 股宽基中存在明确领涨主线的阶段。\n" +
				"核心思路：只拿 2 只操作省心；已在手且仍在榜单前 3 名的品种继续保留，避免小幅波动频繁买卖。\n" +
				"风险控制：跌破 60 日均线或近 20 日明显转弱时立即换出至国债避险。",
			EVRule:           "收盘高于 60 日均线且近 20 日涨跌大于 -0.5% 方可入选",
			SGRule:           "按近 20/60 日波动调整动量得分选前 2 名，保留前 3 名缓冲",
			MMRule:           "入选品种各占 50%，不足 2 只时其余仓位自动配置最强国债 ETF",
			STTPRule:         "每 10 个交易日检查调仓，双边按 0.03% 估算成本",
			ValidationStatus: "已完成 6 年历史防泄漏实测（9/9 参数组合全部盈利）",
		},
		{
			ID:         "CNLimitPullbackRebound",
			Name:       "A 股强势股首阴缩量反包",
			Markets:    []market.Market{market.MarketCN},
			Style:      "短线回调低吸",
			RiskLevel:  "进取",
			Timeframes: "5m / 30m",
			Summary:    "捕捉主线强势股首波上涨后首次缩量回调（未跌停且成交量减半）的二次买点，次日冲高不封板即及时兑现。",
			DetailGuide: "适用行情：主线题材活跃、市场成交充沛、无连续跌停潮的阶段。\n" +
				"核心思路：不去排队追涨停，等首次回调尾盘或次日早盘 5 分钟止跌放量转强后再低吸。\n" +
				"风险控制：跌破回调日低点立刻止损并休息 3 天；避开一字跌停卖不出的标的。",
			EVRule:           "仅在上涨或震荡市开启，弱势横盘期自动休眠",
			SGRule:           "主线强势股首次缩量回调（<=0.6 倍均量）+ 5 分钟止跌转强",
			MMRule:           "单笔风险收紧至总资金 <=0.6%，涨跌停价格自动拦截",
			STTPRule:         "次日反抽滞涨即卖出，跌破回调日低点严格止损 + 休息 3 天",
			ValidationStatus: "模拟账户高弹性观察策略（需配合板块热度使用）",
		},
		// --- HK & US ---
		{
			ID:         "HKUSAdxMomentumSwing",
			Name:       "港美股趋势动量波段",
			Markets:    []market.Market{market.MarketHK, market.MarketUS},
			Style:      "趋势动量",
			RiskLevel:  "平衡",
			Timeframes: "5m / 30m / 1d",
			Summary:    "结合港美股公告消息与 30 分钟趋势强度筛选真突破，自动遵守港股整手规则、印花税和美股日内交易次数限制。",
			DetailGuide: "适用行情：科技龙头、财报突破或大额回购推动的流畅上涨波段。\n" +
				"核心思路：大周期趋势向上 + 30 分钟趋势足够强 + 5 分钟放量站上均线时跟进。\n" +
				"风险控制：港股单手风险超 1% 自动放弃；美股预留日内止损次数；模拟盘每分钟盯盘执行止损。",
			EVRule:           "按大盘强弱控制仓位上限 + 港美股共享购买力按汇率自动折算",
			SGRule:           "30 分钟趋势强 + 5 分钟/30 分钟/日线同时走强（评分 >= 70）",
			MMRule:           "富途模拟账户独立计算，单笔风险 <=1%；港股按整手；美股遵守日内交易次数限制",
			STTPRule:         "固定止损 + 盈利 >=2% 后启用移动止盈（强趋势留宽空间，震荡及时锁利）",
			ValidationStatus: "已完成历史分段回测与参数稳定性检查",
		},
		{
			ID:         "HKSouthboundCCASSFollow",
			Name:       "港股南向资金 + 机构持仓跟随",
			Markets:    []market.Market{market.MarketHK},
			Style:      "资金筹码跟随",
			RiskLevel:  "稳健",
			Timeframes: "30m / 日线",
			Summary:    "结合港股通净买入榜与机构连续 5 日增持变动，等日线和 30 分钟走势企稳后顺势买入，避开冷门小票。",
			DetailGuide: "适用行情：港股核心权重、红利股与科技蓝筹持续获南向资金增配的阶段。\n" +
				"核心思路：只选成交活跃且机构持仓集中度上升的标的，配合 30 分钟均线走多时入场。\n" +
				"风险控制：已计入港股双边手续费与印花税；单手金额超过 1% 风险预算自动放弃。",
			EVRule:           "要求港股行情 90 秒内更新 + 跟随大盘强弱动态控仓",
			SGRule:           "机构连续净增持 + 30 分钟短期均线站上中期均线",
			MMRule:           "按实际每手股数向下取整，扣减 0.1% 印花税成本",
			STTPRule:         "自动止损（约 2 倍波动幅度）+ 10 日滞涨离场，避免长期阴跌",
			ValidationStatus: "已对齐机构持仓延迟口径，适配富途模拟盘",
		},
		{
			ID:         "HKEarningsGapFollow",
			Name:       "港股业绩超预期跳空延续",
			Markets:    []market.Market{market.MarketHK},
			Style:      "财报事件动量",
			RiskLevel:  "平衡",
			Timeframes: "5m / 30m / 1d",
			Summary:    "针对港股通标的盘前/盘后业绩超预期或回购引发的跳空高开，开盘 30 分钟不回补缺口且放量突破高点时介入。",
			DetailGuide: "适用行情：港股财报季、盈喜公告与核心互联网龙头回购季。\n" +
				"核心思路：先排查是否存在“利好兑现/指引下调”风险，仅对可信度高且守住缺口的标的追踪二波突破。\n" +
				"风险控制：现价偏离超过 1.0% 自动拒单，确认单 5 分钟内有效；跌破早盘低点立刻止损。",
			EVRule:           "板块不过热（拥挤度 < 96%）才允许顺势跟进",
			SGRule:           "一手公告催化 + 开盘 30 分钟未补缺口 + 5 分钟放量突破",
			MMRule:           "富途模拟账户风险 <=1% + 整手检查，模拟盘每分钟主动盯止损",
			STTPRule:         "跌破缺口下沿严格止损 + 移动止盈保护利润",
			ValidationStatus: "结合历史信号准确度追踪与模拟盘联调中",
		},
		{
			ID:         "USPostEarningsDriftPEAD",
			Name:       "美股财报后漂移波段",
			Markets:    []market.Market{market.MarketUS},
			Style:      "财报波段",
			RiskLevel:  "平衡",
			Timeframes: "30m / 日线",
			Summary:    "围绕美股财报超预期标的持有 5–20 个交易日，享受机构持续上调预期的上涨惯性，天然避开日内交易次数限制。",
			DetailGuide: "适用行情：美股财报季后，业绩超预期、机构持续上调盈利预测的中期窗口。\n" +
				"核心思路：确认看多逻辑与失效条件，避开首日剧烈波动追高，等 30 分钟均线企稳后再波段持有。\n" +
				"风险控制：隔夜持仓不占用小账户 5 日 3 次日内交易额度，但仍预留至少 1 次用于紧急止损。",
			EVRule:           "自动校验美东交易时间；市场剧烈波动时暂停新买入",
			SGRule:           "财报超预期信号确认 + 30 分钟均线支撑企稳",
			MMRule:           "波段持有 5~20 天省额度；单笔最多亏损 <=1% 总资金",
			STTPRule:         "自动止损（约 2 倍波动幅度）+ 宽幅移动止盈吃足波段",
			ValidationStatus: "经典市场规律策略，正在持续追踪 5 日/20 日胜率",
		},
		{
			ID:         "USVolSqueezeBreakout",
			Name:       "美股低波蓄势突破",
			Markets:    []market.Market{market.MarketUS},
			Style:      "低波转高波",
			RiskLevel:  "平衡",
			Timeframes: "5m / 30m / 1d",
			Summary:    "筛选连续缩量横盘、波动收窄至低位后，放量站上 30 分钟均线突破的美股大市值标的。",
			DetailGuide: "适用行情：美股指数休整后的方向选择阶段，止损空间小，盈亏比高。\n" +
				"核心思路：在波动最小、止损最窄的位置启动时介入，避免涨起来波动变大后追高被洗盘。\n" +
				"风险控制：突破后 10 个交易日涨幅不足 1.5% 则自动离场，避免长期占压资金。",
			EVRule:           "剧烈波动时暂停买入，专抓低波动蓄势刚启动的阶段",
			SGRule:           "30 分钟波动极度收窄 + 5 分钟放量（>=1.25 倍均量）突破均线",
			MMRule:           "富途模拟账户风险 <=1% + 自动预留日内交易次数",
			STTPRule:         "窄幅止损 + 10 日滞涨自动离场",
			ValidationStatus: "回测表现为正期望的候选策略",
		},
		{
			ID:         "USMeanReversionOversold",
			Name:       "美股指数/蓝筹超卖均值回归",
			Markets:    []market.Market{market.MarketUS},
			Style:      "回调均值回归",
			RiskLevel:  "进取",
			Timeframes: "30m / 日线",
			Summary:    "仅针对标普/纳指 ETF 及超大市值盈利蓝筹，在非危机急跌、短期超卖且卖压衰减时分批博弈反弹修复。",
			DetailGuide: "适用行情：没有系统性风险时的技术性急跌回调（长期均线未破）。\n" +
				"核心思路：只选指数或巨头蓝筹防止个股爆雷，等 5 分钟出现止跌缩量信号再试仓。\n" +
				"风险控制：跌破止损立刻离场并休息 3 天，严禁逆势不断补仓摊平。",
			EVRule:           "市场剧烈波动（>=4.5%）时强制关闭，避免下跌途中盲目抄底",
			SGRule:           "仅限高流动性蓝筹/ETF + 5 分钟止跌信号",
			MMRule:           "风险预算减半至 <=0.5% 总资金；止损后休息 3 天不重复买",
			STTPRule:         "反弹至 30 分钟均线即止盈 + 严格止损不扛单",
			ValidationStatus: "带亏损休息期与仓位上限保护的验证版",
		},
		// --- Multi-Market ---
		{
			ID:         "MultiTFResonanceBreakout",
			Name:       "四市场通用 · 多周期放量突破",
			Markets:    []market.Market{market.MarketCN, market.MarketHK, market.MarketUS, market.MarketCrypto},
			Style:      "多周期突破",
			RiskLevel:  "平衡",
			Timeframes: "1m -> 5m / 30m / 1d",
			Summary:    "后台自动将 1 分钟行情合成为 5 分钟、30 分钟和日线，当大周期趋势向上且 5 分钟放量突破均线时提示买入。",
			DetailGuide: "适用行情：四个市场盘中突发利好或关键支撑位放量启动。\n" +
				"核心思路：1）30 分钟收盘在均线之上且日线未破前低（排除利好兑现下跌）；2）5 分钟成交量达到近期均量 1.25 倍以上并突破均线。\n" +
				"风险控制：按账户资金的 0.5%–1% 控制单笔止损仓位；确认单 5 分钟内有效，现价偏离超过 1.0% 自动拒绝成交。",
			EVRule:           "要求行情及时更新（美港A股 90 秒 / 加密 30 秒）+ 按趋势强弱控制仓位",
			SGRule:           "30 分钟/日线趋势未破 + 5 分钟放量（>=1.25 倍均量）突破均线",
			MMRule:           "各市场资金分开核算，自动遵守 T+1、整手和日内交易次数等规则",
			STTPRule:         "建议止损 = 现价减去约 2 倍波动幅度，止损后休息 3 天",
			ValidationStatus: "四市场内置基础默认策略",
		},
		{
			ID:         "AICatalystPullbackAlpha",
			Name:       "AI 消息排查 · 缩量回踩低吸",
			Markets:    []market.Market{market.MarketCN, market.MarketHK, market.MarketUS},
			Style:      "事件低吸",
			RiskLevel:  "稳健",
			Timeframes: "5m / 30m / 1d",
			Summary:    "先由 AI 对当日热门利好做风险排查并记录失效条件，仅在 5 分钟缩量回踩均线企稳时低吸，避免追高被套。",
			DetailGuide: "适用行情：财报或政策重大利好公布后冲高回落、但核心看多逻辑未破坏阶段。\n" +
				"核心思路：同时满足 AI 已记录看多逻辑且未失效，以及 5 分钟缩量回踩 EMA21 不破。\n" +
				"风险控制：跌破预设失效价立即止损；系统会统计各消息来源的 1/5/20 日真实胜率。",
			EVRule:           "板块拥挤度 < 96% 允许低吸，>= 99% 自动减仓",
			SGRule:           "AI 风险排查通过 + 5 分钟缩量回踩均线企稳",
			MMRule:           "单笔风险不超过账户总资金 0.8%",
			STTPRule:         "跌破失效价严格止损 + 10 日未盈利自动离场",
			ValidationStatus: "持续统计前瞻真实胜率（不掺杂事后拟合）",
		},
		// --- CRYPTO ---
		{
			ID:         "CryptoElasticTrendV2",
			Name:       "加密 24×7 弹性趋势追踪 (OKX/币安)",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "全天候动量",
			RiskLevel:  "进取",
			Timeframes: "5m / 30m / 1d",
			Summary:    "要求 30 秒内最新行情，自动计入手续费成本，并随趋势强弱动态调整止盈空间，支持 OKX 与币安自动交易。",
			DetailGuide: "适用行情：BTC、ETH、SOL 等主流币趋势启动与多周期走强阶段。\n" +
				"核心思路：行情在 30 秒内更新 + 30 分钟趋势明确 + 5 分钟短期均线上穿中期均线并放量。\n" +
				"风险控制：剧烈波动（>=4.5%）时立即暂停买入；连亏 3 笔或单日亏损达 2.5% 触发复盘提醒。",
			EVRule:           "要求 30 秒内实时行情 + 剧烈波动时暂停新买入",
			SGRule:           "5 分钟与 30 分钟趋势同步走强 + 主动买盘持续流入",
			MMRule:           "加密模拟账户独立计算 USDT 仓位（单笔风险 <=1%），计入双边手续费",
			STTPRule:         "移动止盈（强趋势留 3.5% 宽空间，震荡 1.8% 及时锁利）+ 连续止损复盘",
			ValidationStatus: "加密自动交易引擎与风险规则双重保护运行中",
		},
		{
			ID:         "CryptoFundingSqueezeWatch",
			Name:       "加密资金费率与持仓轧空反转",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "资金费率反转",
			RiskLevel:  "进取",
			Timeframes: "5m / 30m",
			Summary:    "捕捉合约持仓大增、空头过度拥挤（资金费率明显为负）且现货主动买盘突然放大时的快速反弹波段。",
			DetailGuide: "适用行情：情绪恐慌急跌后空头过度扎堆，同时现货底部开始放量承接。\n" +
				"核心思路：等现货主动买盘转正且 5 分钟站上均线后再顺势介入，不提前盲目抄底。\n" +
				"风险控制：默认仅做现货或低倍逐仓，严格止损绝不扛单。",
			EVRule:           "要求 30 秒内最新行情 + 严格隔离仓位防连环亏损",
			SGRule:           "极端负资金费率 + 合约持仓高位 + 5 分钟现货主动买盘突破",
			MMRule:           "单笔最多亏损不超过账户资金 0.75%",
			STTPRule:         "急涨后费率回归正常或跌破 5 分钟均线及时止盈",
			ValidationStatus: "联动加密资金面数据，当前仅模拟观察",
		},
		{
			ID:         "CryptoGridRangeNeutral",
			Name:       "加密震荡期中性区间低吸",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "震荡区间",
			RiskLevel:  "稳健",
			Timeframes: "30m / 1d",
			Summary:    "专门在加密市场横盘震荡时替代趋势策略，围绕 30 分钟价格箱体下沿低频低吸、上沿止盈。",
			DetailGuide: "适用行情：没有明显涨跌趋势的宽幅横盘震荡期。\n" +
				"核心思路：与趋势策略互补——趋势策略在横盘期减少交易时，本策略用小仓位捕捉区间来回波动。\n" +
				"风险控制：一旦放量跌破箱体下沿超过 2 倍波动幅度，立刻全部卖出止损，不把短线做成深套长线。",
			EVRule:           "仅在横盘震荡期开启，总仓位上限锁定 30%",
			SGRule:           "市场横盘 + 回踩 30 分钟箱体下沿企稳 + 未放量破位",
			MMRule:           "单笔最多亏损不超过账户资金 0.5%",
			STTPRule:         "箱体中上沿止盈；有效跌破下沿立即严格止损",
			ValidationStatus: "与趋势策略互补，降低震荡市反复磨损",
		},
		{
			ID:         "CryptoMarkovFngGuard",
			Name:       "加密 4 小时状态护航 · 情绪回调低吸",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "状态护航低吸",
			RiskLevel:  "稳健",
			Timeframes: "5m / 4h / 日线情绪",
			Summary:    "先用 4 小时市场状态晴雨表过滤掉高波动急跌与极端贪婪过热期，并屏蔽币种自身重大利空快讯，只在平稳上涨或恐慌企稳回踩时低吸。",
			DetailGuide: "适用行情：BTC、ETH、SOL 等主流币经历急跌修复或平稳慢牛阶段。\n" +
				"核心思路：当 4 小时走势处于平稳上涨、未来波动风险可控、且全网情绪未过热时，等待 5 分钟回踩均线企稳后介入。\n" +
				"风险控制：遇到高波动风险期、极度贪婪（>=75）、近 5 日情绪急跌（<=-18）或币种重大负面快讯时自动暂停新开仓；忽略无关宏观地缘杂音。",
			EVRule:           "4 小时市场状态平稳 + 全网情绪未过热未急跌 + 无币种重大负面快讯",
			SGRule:           "平稳上涨期或恐慌修复期（低风险）+ 5 分钟回踩均线企稳",
			MMRule:           "加密模拟账户独立计算 USDT 仓位（单笔风险 <=1%），计入双边手续费",
			STTPRule:         "自动止损 + 移动止盈保护利润；风险升高时暂停加仓",
			ValidationStatus: "已完成近 1 年及 3 年历史数据对比验证（3 币种同步改善）",
		},
		{
			ID:         "CryptoMarkovFngSniper",
			Name:       "加密情绪严选狙击 · 低回撤高胜率",
			Markets:    []market.Market{market.MarketCrypto},
			Style:      "低频严选低吸",
			RiskLevel:  "稳健",
			Timeframes: "5m / 4h / 日线情绪",
			Summary:    "只在 4 小时平稳上涨、未来风险概率低于 22%、情绪不高且 5 分钟深度超卖回踩均线时出手，交易频率更低、回撤控制更严格。",
			DetailGuide: "适用行情：主流币趋势健康但出现短时情绪错杀回调的高胜率窗口。\n" +
				"核心思路：宁可少做不做，同时满足“低风险趋势窗口 + 情绪克制（<=68）+ 5 分钟明显回踩均线”才提示机会。\n" +
				"风险控制：遇币种负面快讯、高波动或情绪过热一律放弃；默认仅在模拟账户中观察与验证。",
			EVRule:           "仅限 4 小时平稳上涨且未来波动风险 <22%，全网情绪 <=68",
			SGRule:           "5 分钟回踩均线企稳且超卖（RSI <=38），综合评分 >=65",
			MMRule:           "加密模拟账户严格控仓（单笔风险 <=0.8%），计入双边手续费",
			STTPRule:         "严格止损不扛单 + 分批锁定利润并移动保护",
			ValidationStatus: "已完成近 1 年及 3 年回撤与胜率验证（低回撤高胜率取向）",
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
