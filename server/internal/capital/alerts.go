package capital

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"intel-hub/internal/model"
)

// AlertSink 复用 intel-hub 统一通知管道（SQLite 归档 + WebSocket 客户端 + Android FCM + 飞书卡片）。
type AlertSink func(ctx context.Context, ev *model.IntelEvent)

// IsCoreBroadIndexETF 判断是否属于国家队核心宽基 ETF（排除行业主题类，避免盘中噪声推送）。
func IsCoreBroadIndexETF(category string) bool {
	switch strings.TrimSpace(category) {
	case "沪深300", "上证50", "中证500", "中证1000", "创业板", "科创板", "上证180", "深证100", "中证A500", "中证2000":
		return true
	default:
		return false
	}
}

func (c *CNCollector) alertSent(ctx context.Context, key string) bool {
	v, err := c.repo.st.GetSetting(ctx, key)
	return err == nil && v == "1"
}

func (c *CNCollector) markAlertSent(ctx context.Context, key string) {
	_ = c.repo.st.SetSetting(ctx, key, "1")
}

// maybeEmitIntradayAlert 盘中核心宽基同期放量预警（>=2.5x 首次推，>=5.0x 极端再补推 1 次，叠加成交额与日均占比底线防小额误报）。
func (c *CNCollector) maybeEmitIntradayAlert(ctx context.Context, w WatchItem, row CNETFDaily, avgDailyTurnover float64, ratioMode string, sampleDays int) {
	if c.onAlert == nil || !IsCoreBroadIndexETF(w.Category) {
		return
	}
	if !row.IsIntraday || row.VolumeSignal != "intraday_surge" || row.VolRatio20 < 2.5 || row.TurnoverRMB < 5e8 {
		return
	}
	if avgDailyTurnover > 0 && row.TurnoverRMB < avgDailyTurnover*0.20 {
		return
	}

	level := 1
	score := 9
	tag := "异常放量"
	if row.VolRatio20 >= 5.0 && row.TurnoverRMB >= 10e8 && (avgDailyTurnover <= 0 || row.TurnoverRMB >= avgDailyTurnover*0.35) {
		level = 2
		score = 10
		tag = "极端放量"
	}

	dedupKey := fmt.Sprintf("cap_alert:%s:%s:intra%d", row.TradeDate, w.Code, level)
	if c.alertSent(ctx, dedupKey) {
		return
	}
	// 若直接跳到 level 2，同时标记 level 1 已发送避免回落补发
	if level == 2 {
		c.markAlertSent(ctx, fmt.Sprintf("cap_alert:%s:%s:intra1", row.TradeDate, w.Code))
	}
	c.markAlertSent(ctx, dedupKey)

	basisLabel := "A股 U 型分时曲线折算"
	if ratioMode == "same_time_hist" && sampleDays > 0 {
		basisLabel = fmt.Sprintf("近 %d 日历史同时段中位数对比", sampleDays)
	}
	toYi := row.TurnoverRMB / 1e8
	title := fmt.Sprintf("【A股宽基盘中%s】%s(%s) 同期量比 %.1fx", tag, w.Name, w.Code, row.VolRatio20)
	summary := fmt.Sprintf("当前成交额 ¥%.2f亿（同期量比 %.2fx，口径：%s），现价 ¥%.3f，疑似大资金盘中显著放量进场，具体净申赎待 19:30 交易所官方份额定性。", toYi, row.VolRatio20, basisLabel, row.ClosePrice)
	impactText := fmt.Sprintf(
		"• 标的：%s（%s.%s · %s）\n• 实时同期量比：%.2fx（阈值 ≥ 2.5x · %s）\n• 当前成交额：¥%.2f 亿元\n• 最新价格：¥%.4f\n• 说明：盘中放量为阶段一实时观测信号，19:30 盘后将叠加官方份额变动定性是否为真实净申购。",
		w.Name, w.Code, w.Exchange, w.Category, row.VolRatio20, basisLabel, toYi, row.ClosePrice,
	)

	ev := &model.IntelEvent{
		EventCode:          fmt.Sprintf("CAP-CN-%s-%s-L%d", strings.ReplaceAll(row.TradeDate, "-", ""), w.Code, level),
		SourceName:         "三地资金流向看板 · A股盘中监控",
		Category:           "finance",
		RawTitle:           title,
		ZhTitle:            title,
		Summary:            summary,
		ImpactAnalysis:     impactText,
		Entities:           []string{w.Name, w.Code, w.Category, "国家队ETF"},
		Score:              score,
		Tier:               model.TierFromScore(score),
		PushStatus:         "pushed",
		VerificationStatus: "confirmed",
		VerificationNote:   basisLabel,
		PublishedAt:        time.Now().Unix(),
	}
	log.Printf("[capital:alert] emitting intraday alert: %s", title)
	c.onAlert(ctx, ev)
}

// maybeEmit5mBurstAlert 盘中核心宽基 5 分钟瞬时突发放量预警（抓取盘中突然大资金扫货）。
func (c *CNCollector) maybeEmit5mBurstAlert(ctx context.Context, w WatchItem, row CNETFDaily, bucket CNIntradayBucket, burstRatio, baseline float64, sampleDays int) {
	if c.onAlert == nil || !IsCoreBroadIndexETF(w.Category) || sampleDays < 5 {
		return
	}
	if bucket.BarTurnoverRMB < 3e8 || burstRatio < 4.0 {
		return
	}
	level := 1
	score := 9
	if bucket.BarTurnoverRMB >= 8e8 && burstRatio >= 8.0 {
		level = 2
		score = 10
	}
	dedupKey := fmt.Sprintf("cap_alert:%s:%s:burst%d", row.TradeDate, w.Code, level)
	if c.alertSent(ctx, dedupKey) {
		return
	}
	if level == 2 {
		c.markAlertSent(ctx, fmt.Sprintf("cap_alert:%s:%s:burst1", row.TradeDate, w.Code))
	}
	c.markAlertSent(ctx, dedupKey)

	barYi := bucket.BarTurnoverRMB / 1e8
	baseYi := baseline / 1e8
	totYi := row.TurnoverRMB / 1e8
	title := fmt.Sprintf("【A股宽基5分钟突发放量】%s(%s) 5m新增 ¥%.1f亿 (%.1fx)", w.Name, w.Code, barYi, burstRatio)
	summary := fmt.Sprintf("近 5 分钟成交额新增 ¥%.2f亿，为近 %d 日同时段 5m 中位数（¥%.2f亿）的 %.1f 倍；当日累计 ¥%.2f亿，现价 ¥%.3f。", barYi, sampleDays, baseYi, burstRatio, totYi, row.ClosePrice)
	impactText := fmt.Sprintf(
		"• 标的：%s（%s.%s · %s）\n• 5 分钟新增成交额：¥%.2f 亿元\n• 历史同时段 5m 中位数：¥%.2f 亿元（近 %d 个交易日）\n• 瞬时放量倍数：%.1fx\n• 当日累计成交额：¥%.2f 亿元\n• 最新价格：¥%.4f",
		w.Name, w.Code, w.Exchange, w.Category, barYi, baseYi, sampleDays, burstRatio, totYi, row.ClosePrice,
	)
	ev := &model.IntelEvent{
		EventCode:          fmt.Sprintf("CAP-CN-%s-%s-B%d", strings.ReplaceAll(row.TradeDate, "-", ""), w.Code, level),
		SourceName:         "三地资金流向看板 · A股盘中监控",
		Category:           "finance",
		RawTitle:           title,
		ZhTitle:            title,
		Summary:            summary,
		ImpactAnalysis:     impactText,
		Entities:           []string{w.Name, w.Code, w.Category, "国家队ETF"},
		Score:              score,
		Tier:               model.TierFromScore(score),
		PushStatus:         "pushed",
		VerificationStatus: "confirmed",
		VerificationNote:   fmt.Sprintf("对比近 %d 日历史同一 5 分钟分桶中位数触发", sampleDays),
		PublishedAt:        time.Now().Unix(),
	}
	log.Printf("[capital:alert] emitting 5m burst alert: %s", title)
	c.onAlert(ctx, ev)
}

// maybeEmitEODSummaryAlert 盘后核心宽基大额净申赎汇总推送（单日合计 >= 30亿 / 单只 >= 15亿 / 有确认放量净申购时，每日仅推 1 条）。
func (c *CNCollector) maybeEmitEODSummaryAlert(ctx context.Context, todayBJ string) {
	if c.onAlert == nil {
		return
	}
	summaries, err := c.repo.ListCNETFSummaries(ctx)
	if err != nil || len(summaries) == 0 {
		return
	}

	var corePool, settled []CNETFSummary
	for _, s := range summaries {
		if !IsCoreBroadIndexETF(s.Category) {
			continue
		}
		corePool = append(corePool, s)
		if !s.IsIntraday && s.LatestDate == todayBJ {
			settled = append(settled, s)
		}
	}
	// 仅部分宽基完成清算时不提前出盘后汇总，避免把未结算标的当成 0 净流
	if len(corePool) > 0 && len(settled)*100 < len(corePool)*80 {
		return
	}

	var core []CNETFSummary
	totalFlowYi := 0.0
	maxAbsYi := 0.0
	var confirmedNames []string
	for _, s := range settled {
		if math.Abs(s.Flow1DYi) < 0.0001 {
			continue
		}
		core = append(core, s)
		totalFlowYi += s.Flow1DYi
		if math.Abs(s.Flow1DYi) > maxAbsYi {
			maxAbsYi = math.Abs(s.Flow1DYi)
		}
		if s.VolumeSignal == "confirmed_inflow" {
			confirmedNames = append(confirmedNames, fmt.Sprintf("%s(%s +¥%.1f亿/%.1fx)", s.Name, s.Code, s.Flow1DYi, s.VolRatio20))
		}
	}
	if len(core) == 0 {
		return
	}
	if math.Abs(totalFlowYi) < 30.0 && maxAbsYi < 15.0 && len(confirmedNames) == 0 {
		return
	}

	dedupKey := fmt.Sprintf("cap_alert:%s:eod_summary", todayBJ)
	if c.alertSent(ctx, dedupKey) {
		return
	}
	c.markAlertSent(ctx, dedupKey)

	sort.Slice(core, func(i, j int) bool {
		return math.Abs(core[i].Flow1DYi) > math.Abs(core[j].Flow1DYi)
	})
	topN := len(core)
	if topN > 6 {
		topN = 6
	}

	dirLabel := "净申购"
	sign := "+"
	if totalFlowYi < 0 {
		dirLabel = "净赎回"
		sign = "-"
	} else if totalFlowYi == 0 {
		sign = ""
	}
	title := fmt.Sprintf("【A股核心宽基盘后简报】%s合计%s %s¥%.1f亿", todayBJ, dirLabel, sign, math.Abs(totalFlowYi))

	var lines []string
	var briefParts []string
	for _, s := range core[:topN] {
		sSign := "+"
		if s.Flow1DYi < 0 {
			sSign = "-"
		} else if s.Flow1DYi == 0 {
			sSign = ""
		}
		lines = append(lines, fmt.Sprintf("• %s（%s）：%s¥%.2f亿（量比 %.2fx）", s.Name, s.Code, sSign, math.Abs(s.Flow1DYi), s.VolRatio20))
		if len(briefParts) < 3 {
			briefParts = append(briefParts, fmt.Sprintf("%s %s¥%.1f亿", s.Name, sSign, math.Abs(s.Flow1DYi)))
		}
	}
	summary := fmt.Sprintf("国家队核心宽基池当日合计%s %s¥%.2f亿；主力前排：%s。", dirLabel, sign, math.Abs(totalFlowYi), strings.Join(briefParts, "、"))
	if len(confirmedNames) > 0 {
		summary += " 盘后确认放量净申购：" + strings.Join(confirmedNames, "、") + "。"
	}

	impactText := fmt.Sprintf("%s 国家队核心宽基盘后份额定性（三源核验）\n• 核心宽基池日净申赎：%s¥%.2f 亿元\n", todayBJ, sign, math.Abs(totalFlowYi))
	if len(confirmedNames) > 0 {
		impactText += fmt.Sprintf("• 确认放量净申购：%s\n", strings.Join(confirmedNames, "、"))
	}
	impactText += "\n当日变动前排明细（RMB）：\n" + strings.Join(lines, "\n")

	ev := &model.IntelEvent{
		EventCode:          fmt.Sprintf("CAP-CN-EOD-%s", strings.ReplaceAll(todayBJ, "-", "")),
		SourceName:         "三地资金流向看板 · 盘后三源定性",
		Category:           "finance",
		RawTitle:           title,
		ZhTitle:            title,
		Summary:            summary,
		ImpactAnalysis:     impactText,
		Entities:           []string{"国家队ETF", "沪深300", "中证500", "中证1000"},
		Score:              9,
		Tier:               model.TierFromScore(9),
		PushStatus:         "pushed",
		VerificationStatus: "confirmed",
		VerificationNote:   "上交所官方 + Tushare Pro fund_share 三源核验",
		PublishedAt:        time.Now().Unix(),
	}
	log.Printf("[capital:alert] emitting EOD summary alert: %s", title)
	c.onAlert(ctx, ev)
}
