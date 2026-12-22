package capital

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var shanghaiTZ = time.FixedZone("Asia/Shanghai", 8*3600)

// CNCollector 负责 A 股国家队核心 ETF 的双源/三源份额校验、历史回填与两阶段放量监控。
type CNCollector struct {
	repo               *Repo
	ts                 *TushareClient
	http               *http.Client
	onProgress         ProgressFunc
	onAlert            AlertSink
	bucketBackfillMu   sync.Mutex
	bucketBackfillDate string
	tencentBaseURL     string
}

func (c *CNCollector) report(cur, total int, stage string) {
	if c.onProgress != nil {
		c.onProgress(cur, total, stage)
	}
}

func NewCNCollector(repo *Repo, tushareToken string) *CNCollector {
	return &CNCollector{
		repo: repo,
		ts:   NewTushareClient(tushareToken),
		http: &http.Client{Timeout: 16 * time.Second},
	}
}

// isLikelySplitOrCorrupt 区分“基金份额折算/拆合股或极端脏点”与“真实巨额护盘申赎”。
// 真实拆合股必然伴随份额与净值反向变动（S_t/S_{t-1} * NAV_t/NAV_{t-1} ≈ 1），而真实大额申购净值不受份额暴增影响。
func isLikelySplitOrCorrupt(prevSh, curSh, prevNAV, curNAV float64) bool {
	if prevSh <= 0 || curSh <= 0 {
		return true
	}
	shRatio := curSh / prevSh
	if shRatio > 4.0 || shRatio < 0.20 {
		return true
	}
	if prevNAV > 0 && curNAV > 0 && math.Abs(shRatio-1.0) > 0.25 {
		navRatio := curNAV / prevNAV
		if math.Abs(shRatio*navRatio-1.0) < 0.12 {
			return true
		}
	}
	return false
}

type cnCurvePoint struct {
	min  int
	frac float64
}

// A 股标准 U 型盘中累积成交占比锚点（早盘集合竞价/开盘显著放量，午间平缓，尾盘翘尾）。
var cnIntradayUCurve = []cnCurvePoint{
	{0, 0.000},
	{5, 0.085},
	{10, 0.130},
	{15, 0.170},
	{30, 0.255},
	{60, 0.375},
	{90, 0.470},
	{120, 0.555},
	{150, 0.650},
	{180, 0.745},
	{210, 0.850},
	{225, 0.915},
	{240, 1.000},
}

// ExpectedCNIntradayCumulativeFraction returns the expected cumulative fraction of daily turnover at elapsedMinutes.
func ExpectedCNIntradayCumulativeFraction(elapsedMinutes int) float64 {
	if elapsedMinutes <= 0 {
		return 0
	}
	if elapsedMinutes >= 240 {
		return 1.0
	}
	for i := 1; i < len(cnIntradayUCurve); i++ {
		prev := cnIntradayUCurve[i-1]
		cur := cnIntradayUCurve[i]
		if elapsedMinutes <= cur.min {
			span := float64(cur.min - prev.min)
			if span <= 0 {
				return cur.frac
			}
			ratio := float64(elapsedMinutes-prev.min) / span
			return prev.frac + (cur.frac-prev.frac)*ratio
		}
	}
	return 1.0
}

func medianPositive(vals []float64) float64 {
	pos := make([]float64, 0, len(vals))
	for _, v := range vals {
		if v > 0 {
			pos = append(pos, v)
		}
	}
	n := len(pos)
	if n == 0 {
		return 0
	}
	sort.Float64s(pos)
	if n%2 == 1 {
		return pos[n/2]
	}
	return (pos[n/2-1] + pos[n/2]) / 2.0
}

func avgPositive(vals []float64) float64 {
	sum := 0.0
	cnt := 0
	for _, v := range vals {
		if v > 0 {
			sum += v
			cnt++
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

// ElapsedToBucketMin maps elapsed trading minutes (1..240) to the ceiling 5-minute bucket (5, 10, ..., 240).
func ElapsedToBucketMin(elapsedMin int) int {
	if elapsedMin <= 5 {
		return 5
	}
	if elapsedMin >= 240 {
		return 240
	}
	return ((elapsedMin + 4) / 5) * 5
}

// ComputeVolRatio20 两阶段量比计算：盘中按 A 股 U 型累积曲线折算，盘后按全天计算。
func ComputeVolRatio20(turnover float64, prevTurnovers []float64, elapsedMinutes int) float64 {
	if turnover <= 0 || len(prevTurnovers) == 0 {
		return 0
	}
	ma := avgPositive(prevTurnovers)
	if ma <= 0 {
		return 0
	}
	if elapsedMinutes <= 0 || elapsedMinutes >= 240 {
		return turnover / ma
	}
	expected := ma * ExpectedCNIntradayCumulativeFraction(elapsedMinutes)
	if expected <= 0 {
		return 0
	}
	return turnover / expected
}

// ComputeSameTimeVolRatio prefers median cumulative turnover from identical 5m buckets across >=5 prior days,
// linearly interpolating between adjacent 5m buckets, and falls back to the U-curve ratio otherwise.
func ComputeSameTimeVolRatio(
	turnover float64,
	elapsedMinutes int,
	prevDailyTurnovers []float64,
	loHist, hiHist []CNIntradayBucket,
) (volRatio float64, sampleDays int, mode string) {
	if turnover <= 0 {
		return 0, 0, "none"
	}
	if elapsedMinutes <= 0 || elapsedMinutes >= 240 {
		return ComputeVolRatio20(turnover, prevDailyTurnovers, 240), len(prevDailyTurnovers), "eod_daily"
	}
	lo := (elapsedMinutes / 5) * 5
	hi := lo
	if elapsedMinutes%5 != 0 {
		hi = lo + 5
	}
	if hi > 240 {
		hi = 240
	}
	hiVals := make([]float64, 0, len(hiHist))
	for _, b := range hiHist {
		if b.CumTurnoverRMB > 0 {
			hiVals = append(hiVals, b.CumTurnoverRMB)
		}
	}
	loVals := make([]float64, 0, len(loHist))
	if lo > 0 {
		for _, b := range loHist {
			if b.CumTurnoverRMB > 0 {
				loVals = append(loVals, b.CumTurnoverRMB)
			}
		}
	}
	if len(hiVals) >= 5 && (lo == 0 || len(loVals) >= 5) {
		baseHi := medianPositive(hiVals)
		baseLo := 0.0
		days := len(hiVals)
		if lo > 0 {
			baseLo = medianPositive(loVals)
			if len(loVals) < days {
				days = len(loVals)
			}
		}
		var expected float64
		if hi == lo {
			expected = baseHi
		} else {
			frac := float64(elapsedMinutes-lo) / float64(hi-lo)
			expected = baseLo + (baseHi-baseLo)*frac
		}
		if expected > 0 {
			return turnover / expected, days, "same_time_hist"
		}
	}
	return ComputeVolRatio20(turnover, prevDailyTurnovers, elapsedMinutes), len(prevDailyTurnovers), "u_curve_fallback"
}

// Compute5mBurstRatio compares a 5m bucket's incremental turnover against >=5 prior days' median for the same bucket.
func Compute5mBurstRatio(barTurnover float64, histBuckets []CNIntradayBucket) (ratio, baseline float64, sampleDays int) {
	if barTurnover <= 0 || len(histBuckets) == 0 {
		return 0, 0, 0
	}
	vals := make([]float64, 0, len(histBuckets))
	for _, b := range histBuckets {
		if b.BarTurnoverRMB > 0 {
			vals = append(vals, b.BarTurnoverRMB)
		}
	}
	if len(vals) < 5 {
		return 0, 0, len(vals)
	}
	med := medianPositive(vals)
	if med <= 0 {
		return 0, 0, len(vals)
	}
	return barTurnover / med, med, len(vals)
}

func hhmmToCNBucketMin(hhmm string) int {
	if len(hhmm) != 4 {
		return 0
	}
	hh, err1 := strconv.Atoi(hhmm[:2])
	mm, err2 := strconv.Atoi(hhmm[2:])
	if err1 != nil || err2 != nil {
		return 0
	}
	total := hh*60 + mm
	// 上午 09:35(575)..11:30(690) -> 5..120
	if total >= 575 && total <= 690 {
		return total - 570
	}
	// 下午 13:05(785)..15:00(900) -> 125..240
	if total >= 785 && total <= 900 {
		return 120 + (total - 780)
	}
	return 0
}

// ParseTencentM5ToBuckets converts Tencent m5 kline rows into cumulative/per-bar 5-minute buckets.
// Incomplete leading days (missing bucket_min == 5) are skipped to keep cumulative baselines exact.
func ParseTencentM5ToBuckets(code, txKey string, body []byte) ([]CNIntradayBucket, error) {
	var payload struct {
		Data map[string]struct {
			M5 [][]json.RawMessage `json:"m5"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	entry, ok := payload.Data[txKey]
	if !ok || len(entry.M5) == 0 {
		return nil, nil
	}
	type rawBar struct {
		bucketMin int
		barTurn   float64
	}
	byDate := make(map[string][]rawBar)
	for _, r := range entry.M5 {
		if len(r) < 6 {
			continue
		}
		var tsStr string
		if err := json.Unmarshal(r[0], &tsStr); err != nil || len(tsStr) < 12 {
			continue
		}
		bMin := hhmmToCNBucketMin(tsStr[8:12])
		if bMin <= 0 || bMin > 240 || bMin%5 != 0 {
			continue
		}
		parseNum := func(raw json.RawMessage) float64 {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
				return v
			}
			var f float64
			_ = json.Unmarshal(raw, &f)
			return f
		}
		closePx := parseNum(r[2])
		highPx := parseNum(r[3])
		lowPx := parseNum(r[4])
		volLots := parseNum(r[5])
		if volLots <= 0 || closePx <= 0 {
			continue
		}
		typPx := (closePx + highPx + lowPx) / 3.0
		if typPx <= 0 {
			typPx = closePx
		}
		dateStr := tsStr[0:4] + "-" + tsStr[4:6] + "-" + tsStr[6:8]
		byDate[dateStr] = append(byDate[dateStr], rawBar{
			bucketMin: bMin,
			barTurn:   volLots * 100.0 * typPx,
		})
	}
	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	nowUnix := time.Now().Unix()
	var out []CNIntradayBucket
	for _, d := range dates {
		bars := byDate[d]
		sort.Slice(bars, func(i, j int) bool { return bars[i].bucketMin < bars[j].bucketMin })
		// Skip incomplete leading day so cumulative turnover baseline is never understated.
		if len(bars) == 0 || bars[0].bucketMin > 5 {
			continue
		}
		cum := 0.0
		seen := make(map[int]bool, len(bars))
		for _, rb := range bars {
			if seen[rb.bucketMin] {
				continue
			}
			seen[rb.bucketMin] = true
			cum += rb.barTurn
			out = append(out, CNIntradayBucket{
				Code:           code,
				TradeDate:      d,
				BucketMin:      rb.bucketMin,
				CumTurnoverRMB: cum,
				BarTurnoverRMB: rb.barTurn,
				UpdatedAt:      nowUnix,
			})
		}
	}
	return out, nil
}

// BackfillIntradayBucketsFromTencent seeds ~12 complete trading days of 5m buckets once per day per collector.
func (c *CNCollector) BackfillIntradayBucketsFromTencent(ctx context.Context, watches []WatchItem) int {
	todayBJ := time.Now().In(shanghaiTZ).Format("2006-01-02")
	c.bucketBackfillMu.Lock()
	if c.bucketBackfillDate == todayBJ {
		c.bucketBackfillMu.Unlock()
		return 0
	}
	c.bucketBackfillDate = todayBJ
	c.bucketBackfillMu.Unlock()

	baseURL := strings.TrimRight(strings.TrimSpace(c.tencentBaseURL), "/")
	if baseURL == "" {
		baseURL = "https://ifzq.gtimg.cn"
	}
	totalDays := 0
	filledSyms := 0
	for _, w := range watches {
		if ctx.Err() != nil {
			break
		}
		if cnt, err := c.repo.CountCNIntradayBucketDays(ctx, w.Code); err == nil && cnt >= 10 {
			continue
		}
		prefix := "sz"
		if strings.EqualFold(w.Exchange, "SH") || strings.HasPrefix(w.Code, "5") || strings.HasPrefix(w.Code, "6") {
			prefix = "sh"
		}
		txKey := prefix + w.Code
		endpoint := fmt.Sprintf("%s/appstock/app/kline/mkline?param=%s,m5,,640", baseURL, txKey)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err := c.http.Do(req)
		if err != nil {
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		if rerr != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		buckets, perr := ParseTencentM5ToBuckets(w.Code, txKey, body)
		if perr != nil || len(buckets) == 0 {
			continue
		}
		// Never let historical backfill overwrite today's live intraday buckets with partial snapshots.
		filtered := make([]CNIntradayBucket, 0, len(buckets))
		daySet := make(map[string]bool)
		for _, b := range buckets {
			if b.TradeDate < todayBJ {
				filtered = append(filtered, b)
				daySet[b.TradeDate] = true
			}
		}
		if len(filtered) == 0 {
			continue
		}
		if err := c.repo.UpsertCNIntradayBucketsBatch(ctx, filtered); err == nil {
			filledSyms++
			totalDays += len(daySet)
		}
		select {
		case <-ctx.Done():
			return filledSyms
		case <-time.After(120 * time.Millisecond):
		}
	}
	if filledSyms > 0 {
		log.Printf("[capital:cn] backfilled Tencent m5 intraday buckets: %d ETFs (%d symbol-days)", filledSyms, totalDays)
	}
	return filledSyms
}

// ClassifyVolumeSignal 阶段一盘中预警 + 阶段二盘后份额定性。
func ClassifyVolumeSignal(volRatio float64, netFlowYi float64, isIntraday bool) string {
	if volRatio < 2.5 {
		return "normal"
	}
	if isIntraday {
		return "intraday_surge"
	}
	if netFlowYi > 0 {
		return "confirmed_inflow"
	}
	return "high_turnover"
}

// ElapsedCNTradingMinutes 返回当前北京时间在 A 股 240 分钟交易时段中的已开盘分钟数；非盘中返回 240。
func ElapsedCNTradingMinutes(now time.Time) (int, bool) {
	bj := now.In(shanghaiTZ)
	wd := bj.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return 240, false
	}
	minOfDay := bj.Hour()*60 + bj.Minute()
	// 上午 09:30 (570) - 11:30 (690)
	if minOfDay >= 570 && minOfDay <= 690 {
		return minOfDay - 570, true
	}
	// 午休 11:31 - 12:59 不再轮询上游，静默等待下午开盘
	if minOfDay > 690 && minOfDay < 780 {
		return 120, false
	}
	// 下午 13:00 (780) - 15:00 (900)
	if minOfDay >= 780 && minOfDay < 900 {
		return 120 + (minOfDay - 780), true
	}
	return 240, false
}

// SyncAll 执行 A 股国家队核心 ETF 完整同步（含首次 60 日历史回填 + 双源份额校验）。
func (c *CNCollector) SyncAll(ctx context.Context, intradayOnly bool) error {
	watches, err := c.repo.ListWatchlist(ctx, "cn_etf")
	if err != nil {
		return err
	}
	if len(watches) == 0 {
		return nil
	}

	elapsedMin, isIntraday := ElapsedCNTradingMinutes(time.Now())
	if intradayOnly && !isIntraday {
		return nil
	}

	// 1. 批量拉取东财精确总份额 f38 + 实时价 f2 + 成交额 f6（盘中仅发这 1 次批量请求；失败自动降级腾讯全球 CDN）
	// 盘中轻量轮询不得写入全局 SyncProgress，否则 Running 会卡死至收盘。
	if !intradayOnly {
		c.report(5, 100, "拉取实时行情与官方份额...")
	}
	emMap, err := c.fetchEastmoneyQuotes(ctx, watches)
	var txMap map[string]txQuote
	emFromTencent := false
	if err != nil || len(emMap) == 0 {
		if fetched, txErr := c.fetchTencentQuotes(ctx, watches); txErr == nil && len(fetched) > 0 {
			txMap = fetched
			emMap = tencentQuotesToEM(fetched)
			emFromTencent = true
			if err != nil {
				log.Printf("[capital:cn] eastmoney quotes failed (%v), degraded to tencent quotes (%d/%d)", err, len(emMap), len(watches))
			}
			err = nil
		} else if err == nil && txErr != nil {
			err = txErr
		}
	}
	if err != nil {
		if !intradayOnly {
			c.repo.SetSyncStatus(ctx, SyncStatus{Market: "cn_etf", Status: "error", ErrorMsg: err.Error(), SourceLabel: "SSE/东财/腾讯双源"})
		}
		return err
	}

	todayBJ := time.Now().In(shanghaiTZ).Format("2006-01-02")

	// 盘中轻量模式：仅使用上述 1 次批量请求更新实时价、实时成交额、5m分桶轨迹与真实历史同期量比
	if intradayOnly {
		c.BackfillIntradayBucketsFromTencent(ctx, watches)
		bucketMin := ElapsedToBucketMin(elapsedMin)
		loMin := (elapsedMin / 5) * 5
		hiMin := loMin
		if elapsedMin%5 != 0 {
			hiMin = loMin + 5
		}
		if hiMin > 240 {
			hiMin = 240
		}
		nowUnix := time.Now().Unix()
		var updates []CNETFDaily
		var bucketUpdates []CNIntradayBucket
		for _, w := range watches {
			em, ok := emMap[w.Code]
			if !ok || em.TurnoverRMB <= 0 {
				continue
			}
			if em.QuoteDate != "" && em.QuoteDate != todayBJ {
				// 节假日/休市时行情源仍返回上一交易日全天成交额，跳过以免算出极端假放量
				continue
			}
			existing, _ := c.repo.GetCNETFSeries(ctx, w.Code, 25)
			var prevTurnovers []float64
			prevShares := em.Shares
			prevNAV := em.Close
			for _, row := range existing {
				if row.TradeDate < todayBJ {
					if row.TotalShares > 0 {
						prevShares = row.TotalShares
					}
					if row.NAV > 0 {
						prevNAV = row.NAV
					}
					if row.TurnoverRMB > 0 {
						prevTurnovers = append(prevTurnovers, row.TurnoverRMB)
					}
				}
			}
			if len(prevTurnovers) > 20 {
				prevTurnovers = prevTurnovers[len(prevTurnovers)-20:]
			}
			avgDailyTurnover := avgPositive(prevTurnovers)

			dayBuckets, _ := c.repo.GetCNIntradayDayBuckets(ctx, w.Code, todayBJ)
			prevBucketCum := 0.0
			for bm, b := range dayBuckets {
				if bm < bucketMin && b.CumTurnoverRMB > prevBucketCum {
					prevBucketCum = b.CumTurnoverRMB
				}
			}
			curBarTurn := em.TurnoverRMB - prevBucketCum
			if curBarTurn < 0 {
				curBarTurn = 0
			}
			curBucket := CNIntradayBucket{
				Code:           w.Code,
				TradeDate:      todayBJ,
				BucketMin:      bucketMin,
				CumTurnoverRMB: em.TurnoverRMB,
				BarTurnoverRMB: curBarTurn,
				UpdatedAt:      nowUnix,
			}
			bucketUpdates = append(bucketUpdates, curBucket)

			var loHist, hiHist []CNIntradayBucket
			if loMin > 0 {
				loHist, _ = c.repo.GetCNIntradayBucketHistory(ctx, w.Code, loMin, todayBJ, 20)
			}
			if hiMin == loMin && len(loHist) > 0 {
				hiHist = loHist
			} else {
				hiHist, _ = c.repo.GetCNIntradayBucketHistory(ctx, w.Code, hiMin, todayBJ, 20)
			}

			// 开盘前 15 分钟（09:30-09:44）集合竞价与开盘换手天然偏高，仅记录分桶和面板数值，不触发放量假警报
			volRatio := 0.0
			sampleDays := 0
			ratioMode := "warmup"
			sig := "normal"
			if elapsedMin >= 5 {
				volRatio, sampleDays, ratioMode = ComputeSameTimeVolRatio(em.TurnoverRMB, elapsedMin, prevTurnovers, loHist, hiHist)
				if elapsedMin >= 15 {
					sig = ClassifyVolumeSignal(volRatio, 0, true)
				}
			}
			note := "盘中U型曲线折算量比（历史分桶积累中，份额待收盘清算）"
			if ratioMode == "same_time_hist" {
				note = fmt.Sprintf("盘中历史同期量比（对比近%d日同时段中位数，份额待收盘清算）", sampleDays)
			}
			row := CNETFDaily{
				Code:          w.Code,
				TradeDate:     todayBJ,
				TotalShares:   prevShares,
				ShareDelta:    0,
				NAV:           prevNAV,
				ClosePrice:    em.Close,
				TurnoverRMB:   em.TurnoverRMB,
				NetFlowRMB:    0,
				VolRatio20:    volRatio,
				VolumeSignal:  sig,
				IsIntraday:    true,
				VerifyStatus:  "SINGLE_SOURCE",
				SourceNote:    note,
				PrimaryShares: prevShares,
			}
			updates = append(updates, row)
			if elapsedMin >= 15 {
				c.maybeEmitIntradayAlert(ctx, w, row, avgDailyTurnover, ratioMode, sampleDays)
				// Evaluate 5m burst on the latest completed bucket when just entering a new bucket, else current bucket.
				evalBucket := curBucket
				if prevB, hasPrev := dayBuckets[bucketMin-5]; hasPrev && (elapsedMin%5 == 1 || curBarTurn < prevB.BarTurnoverRMB*0.5) && prevB.BarTurnoverRMB >= 3e8 {
					evalBucket = prevB
				}
				evalHist := hiHist
				if evalBucket.BucketMin != hiMin {
					evalHist, _ = c.repo.GetCNIntradayBucketHistory(ctx, w.Code, evalBucket.BucketMin, todayBJ, 20)
				}
				burstRatio, burstBase, burstDays := Compute5mBurstRatio(evalBucket.BarTurnoverRMB, evalHist)
				if burstDays >= 5 {
					c.maybeEmit5mBurstAlert(ctx, w, row, evalBucket, burstRatio, burstBase, burstDays)
				}
			}
		}
		if len(bucketUpdates) > 0 {
			_ = c.repo.UpsertCNIntradayBucketsBatch(ctx, bucketUpdates)
		}
		if len(updates) > 0 {
			_ = c.repo.UpsertCNETFDailyBatch(ctx, updates)
		}
		return nil
	}

	// 2. 批量拉取腾讯 CDN 行情（用于深市反算核验 + 备源；若已降级拉取则直接复用）
	if len(txMap) == 0 {
		txMap, _ = c.fetchTencentQuotes(ctx, watches)
	}
	// 3. 拉取上交所官方每日 ETF 规模（沪市主源）
	sseMap, sseDate, _ := c.fetchSSEScaleMapByDate(ctx, "")
	latestDate := sseDate
	if latestDate == "" {
		latestDate = todayBJ
	}
	// 4. 优先用 Tushare fund_nav(market="E") 按净值日 1 次批量拉取全市场场内 ETF 净值，减少逐只请求东财 lsjz
	var batchNAVMap map[string]float64
	batchNAVDate := ""
	if c.ts.Enabled() {
		batchNAVMap, batchNAVDate = c.fetchBatchLatestNAV(ctx, latestDate)
	}

	synced := 0
	for _, w := range watches {
		if ctx.Err() != nil {
			break
		}
		existing, _ := c.repo.GetCNETFSeries(ctx, w.Code, 95)
		// 首次或不足 85 个交易日时回填近 95 个交易日 NAV + 成交额基线
		if len(existing) < 85 && !intradayOnly {
			if err := c.backfillHistory(ctx, w); err != nil {
				log.Printf("[capital:cn] backfill %s warn: %v", w.Code, err)
			}
			existing, _ = c.repo.GetCNETFSeries(ctx, w.Code, 95)
		}

		em, hasEM := emMap[w.Code]
		if !hasEM {
			continue
		}
		primaryShares, backupShares, verifyStatus, sourceNote, ok := resolveCNPrimaryShareBaseline(w, em, emFromTencent, txMap, sseMap)
		if !ok {
			continue
		}

		// 最新官方单位净值（优先使用批量 fund_nav 结果，缺失时回退东财 lsjz）
		var nav float64
		var navDate string
		if batchNAVMap != nil {
			if bn, ok := batchNAVMap[toTSCode(w.Code, w.Exchange)]; ok && bn > 0 {
				nav = bn
				navDate = batchNAVDate
			}
		}
		if nav <= 0 {
			nav, navDate = c.fetchLatestNAV(ctx, w.Code)
		}
		if nav <= 0 {
			nav = em.Close
		}
		rowIntraday := isIntraday
		if rowIntraday && em.QuoteDate != "" && em.QuoteDate != todayBJ {
			rowIntraday = false
		}
		tradeDate := navDate
		if rowIntraday {
			tradeDate = todayBJ
		} else if w.Exchange == "SH" && sseDate != "" {
			// 沪市以官方份额日为准，避免份额日与净值日错位串写
			tradeDate = sseDate
			if navDate != "" && navDate != sseDate {
				// 净值尚未更新到份额日时，沿用上一已公布净值，不把今日份额写入昨日
				nav = c.fetchHistoricalNAVOnOrBefore(ctx, w.Code, w.Exchange, sseDate)
				if nav <= 0 {
					nav = em.Close
				}
			}
		} else if tradeDate == "" {
			tradeDate = latestDate
		}
		if tradeDate == "" {
			tradeDate = todayBJ
		}
		if tradeDate > latestDate {
			latestDate = tradeDate
		}

		if w.Exchange == "SH" {
			if sseSh, ok := sseMap[w.Code]; ok && sseSh > 0 && sseDate == tradeDate {
				primaryShares = sseSh
				backupShares = em.Shares
				diffEM := math.Abs(sseSh-em.Shares) / sseSh
				diffTX := 1.0
				if tx, ok := txMap[w.Code]; ok && tx.Close > 0 && tx.MktCapYi > 0 {
					txSh := (tx.MktCapYi * 1e8) / tx.Close
					diffTX = math.Abs(sseSh-txSh) / sseSh
					if diffTX < diffEM {
						backupShares = txSh
					}
				}
				switch {
				case diffEM <= 0.005 || diffTX <= 0.01:
					verifyStatus = "VERIFIED"
					sourceNote = "上交所官方 + 备源双源核验通过"
				default:
					verifyStatus = "SINGLE_SOURCE"
					sourceNote = "上交所官方披露份额（以交易所终值为准）"
				}
			}
		}

		// 提取前 20 日成交额与前一日份额/净值计算真实 ΔS(t) 与两阶段量比
		var prevTurnovers []float64
		prevShares := 0.0
		prevNAV := 0.0
		for _, row := range existing {
			if row.TradeDate < tradeDate {
				prevShares = row.TotalShares
				prevNAV = row.NAV
				if prevNAV <= 0 {
					prevNAV = row.ClosePrice
				}
				if row.TurnoverRMB > 0 {
					prevTurnovers = append(prevTurnovers, row.TurnoverRMB)
				}
			}
		}
		if len(prevTurnovers) > 20 {
			prevTurnovers = prevTurnovers[len(prevTurnovers)-20:]
		}

		shareDelta := 0.0
		netFlowYi := 0.0
		if prevShares > 0 {
			if !isLikelySplitOrCorrupt(prevShares, primaryShares, prevNAV, nav) {
				shareDelta = primaryShares - prevShares
				netFlowYi = (shareDelta * nav) / 1e8
			} else {
				verifyStatus = "WARN"
				sourceNote = "检测到份额折算或极端突变，已触发熔断保护"
			}
		}

		volRatio := ComputeVolRatio20(em.TurnoverRMB, prevTurnovers, elapsedMin)
		sig := ClassifyVolumeSignal(volRatio, netFlowYi, rowIntraday)
		closePrice := em.Close
		turnoverRMB := em.TurnoverRMB
		// 非盘中且行情日期晚于当前落地日期（如 T 日尚未披露 T-1 份额/净值），保留原有该日行情成交，不以 T 日成交覆盖 T-1
		if em.QuoteDate != "" && em.QuoteDate != tradeDate {
			for _, ex := range existing {
				if ex.TradeDate == tradeDate && (ex.ClosePrice > 0 || ex.TurnoverRMB > 0) {
					closePrice = ex.ClosePrice
					turnoverRMB = ex.TurnoverRMB
					volRatio = ex.VolRatio20
					sig = ex.VolumeSignal
					break
				}
			}
		}

		row := CNETFDaily{
			Code:          w.Code,
			TradeDate:     tradeDate,
			TotalShares:   primaryShares,
			ShareDelta:    shareDelta,
			NAV:           nav,
			ClosePrice:    closePrice,
			TurnoverRMB:   turnoverRMB,
			NetFlowRMB:    netFlowYi,
			VolRatio20:    volRatio,
			VolumeSignal:  sig,
			IsIntraday:    rowIntraday,
			VerifyStatus:  verifyStatus,
			SourceNote:    sourceNote,
			PrimaryShares: primaryShares,
			BackupShares:  backupShares,
		}
		if err := c.repo.UpsertCNETFDailyBatch(ctx, []CNETFDaily{row}); err == nil {
			synced++
		}
		c.report(10+(synced*30)/maxInt(1, len(watches)), 100, fmt.Sprintf("核验当日份额 %s (%d/%d)", w.Code, synced, len(watches)))
	}

	if !intradayOnly {
		c.report(42, 100, "检查上交所近月官方份额...")
		sinceSSE := time.Now().In(shanghaiTZ).AddDate(0, 0, -145).Format("2006-01-02")
		c.backfillSSEHistoricalShares(ctx, watches, sinceSSE)
		if c.ts.Enabled() {
			since90 := time.Now().In(shanghaiTZ).AddDate(0, 0, -145).Format("2006-01-02")
			c.report(55, 100, "Tushare Pro fund_share 回填近90交易日沪深官方份额...")
			c.backfillTushareHistoricalShares(ctx, watches, since90)
		}
		c.report(85, 100, "更新最新定期报告机构持仓占比...")
		c.syncInstitutionalHolders(ctx, watches)
		c.BackfillIntradayBucketsFromTencent(ctx, watches)
		_ = c.repo.PruneOldCNIntradayBuckets(ctx, 35)
	}

	srcLabel := "上交所官方 + 东财精确总份额 + 腾讯CDN双源核验"
	if c.ts.Enabled() {
		srcLabel = "上交所/东财/腾讯 + Tushare Pro fund_share 三源核验"
	}
	if !intradayOnly {
		if settledSums, err := c.repo.ListCNETFSummaries(ctx); err == nil {
			for _, s := range settledSums {
				if !s.IsIntraday && s.LatestDate > latestDate {
					latestDate = s.LatestDate
				}
			}
		}
	}
	c.repo.SetSyncStatus(ctx, SyncStatus{
		Market:      "cn_etf",
		Status:      "ok",
		DataAsOf:    latestDate,
		ItemCount:   synced,
		SourceLabel: srcLabel,
	})
	if !intradayOnly && latestDate == todayBJ {
		c.maybeEmitEODSummaryAlert(ctx, todayBJ)
	}
	return nil
}

type emQuote struct {
	Close       float64
	TurnoverRMB float64
	Shares      float64
	QuoteDate   string // 行情日期（北京时间 YYYY-MM-DD），休市时为上一交易日
}

const (
	// 2026-12 起东财 /api/qt/ulist.np/get 在本机各出口（直连/代理/VPS）均被断连，
	// 改用 /api/qt/ulist/get + 完整参数后可用；该接口单次 secids 超过约 13 只时也会被断，
	// 因此按 12 只一批请求后合并。
	emUlistEndpoint     = "https://push2.eastmoney.com/api/qt/ulist/get"
	defaultEMUlistToken = "bd1d9ddb04089700cf9c27f6f7426281"
	emUlistBatch        = 12
)

func eastmoneyUlistToken() string {
	if v := strings.TrimSpace(os.Getenv("INTEL_EASTMONEY_UT_TOKEN")); v != "" {
		return v
	}
	return defaultEMUlistToken
}

type emUlistRow struct {
	Code     string `json:"f12"`
	Close    any    `json:"f2"`
	Vol      any    `json:"f5"`
	Turnover any    `json:"f6"`
	Shares   any    `json:"f38"`
	TS       any    `json:"f124"`
}

func (c *CNCollector) fetchEastmoneyQuotes(ctx context.Context, watches []WatchItem) (map[string]emQuote, error) {
	secids := make([]string, 0, len(watches))
	for _, w := range watches {
		prefix := "0"
		if w.Exchange == "SH" || strings.HasPrefix(w.Code, "5") {
			prefix = "1"
		}
		secids = append(secids, prefix+"."+w.Code)
	}
	rows, err := fetchEastmoneyUlist(ctx, c.http, "", secids, "f2,f6,f12,f13,f20,f38,f124")
	if err != nil {
		return nil, err
	}
	out := make(map[string]emQuote, len(rows))
	for _, d := range rows {
		if d.Code != "" {
			out[d.Code] = emQuote{
				Close:       toFloat(d.Close),
				TurnoverRMB: toFloat(d.Turnover),
				Shares:      toFloat(d.Shares),
				QuoteDate:   eastmoneyQuoteDate(d.TS),
			}
		}
	}
	return out, nil
}

func fetchEastmoneyUlist(ctx context.Context, client *http.Client, endpoint string, secids []string, fields string) ([]emUlistRow, error) {
	if len(secids) == 0 {
		return nil, nil
	}
	if endpoint == "" {
		endpoint = emUlistEndpoint
	}
	var all []emUlistRow
	for start := 0; start < len(secids); start += emUlistBatch {
		end := start + emUlistBatch
		if end > len(secids) {
			end = len(secids)
		}
		batch, err := fetchEMUlistBatch(ctx, client, endpoint, secids[start:end], fields)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
	}
	return all, nil
}

func fetchEMUlistBatch(ctx context.Context, client *http.Client, endpoint string, secids []string, fields string) ([]emUlistRow, error) {
	u := endpoint + "?fltt=2&invt=2&fields=" + url.QueryEscape(fields) +
		"&secids=" + url.QueryEscape(strings.Join(secids, ",")) +
		"&pn=1&pz=60&po=1&np=1&ut=" + url.QueryEscape(eastmoneyUlistToken()) + "&dect=1"

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * 3 * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("eastmoney ulist http %d", resp.StatusCode)
			resp.Body.Close()
			continue
		}
		rows, decErr := decodeEMUlistRows(resp.Body)
		resp.Body.Close()
		if decErr != nil {
			lastErr = decErr
			continue
		}
		return rows, nil
	}
	return nil, fmt.Errorf("eastmoney ulist failed after retries: %w", lastErr)
}

func decodeEMUlistRows(r io.Reader) ([]emUlistRow, error) {
	var payload struct {
		Data struct {
			Diff []emUlistRow `json:"diff"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 2*1024*1024)).Decode(&payload); err != nil {
		return nil, err
	}
	return payload.Data.Diff, nil
}

type txQuote struct {
	Close       float64
	TurnoverRMB float64
	MktCapYi    float64
	QuoteDate   string
}

func tencentQuotesToEM(txMap map[string]txQuote) map[string]emQuote {
	out := make(map[string]emQuote, len(txMap))
	for code, tq := range txMap {
		sh := 0.0
		if tq.Close > 0 && tq.MktCapYi > 0 {
			sh = (tq.MktCapYi * 1e8) / tq.Close
		}
		out[code] = emQuote{Close: tq.Close, TurnoverRMB: tq.TurnoverRMB, Shares: sh, QuoteDate: tq.QuoteDate}
	}
	return out
}

func resolveCNPrimaryShareBaseline(w WatchItem, em emQuote, emFromTencent bool, txMap map[string]txQuote, sseMap map[string]float64) (primaryShares, backupShares float64, verifyStatus, sourceNote string, ok bool) {
	primaryShares = em.Shares
	if primaryShares <= 0 && w.Exchange == "SH" {
		if sseSh := sseMap[w.Code]; sseSh > 0 {
			primaryShares = sseSh
		}
	}
	if primaryShares <= 0 {
		return 0, 0, "", "", false
	}

	if emFromTencent {
		return primaryShares, 0, "SINGLE_SOURCE", "腾讯CDN估算份额（东财降级）", true
	}

	verifyStatus = "SINGLE_SOURCE"
	sourceNote = "东财官方总份额(f38)"
	if w.Exchange != "SH" {
		if tx, exists := txMap[w.Code]; exists && tx.Close > 0 && tx.MktCapYi > 0 {
			backupShares = (tx.MktCapYi * 1e8) / tx.Close
			if math.Abs(primaryShares-backupShares)/primaryShares <= 0.01 {
				verifyStatus = "VERIFIED"
				sourceNote = "东财f38 + 腾讯CDN 双源核验通过"
			} else {
				sourceNote = "东财精确总份额(f38)"
			}
		}
	}
	return primaryShares, backupShares, verifyStatus, sourceNote, true
}

func (c *CNCollector) fetchTencentQuotes(ctx context.Context, watches []WatchItem) (map[string]txQuote, error) {
	codes := make([]string, 0, len(watches))
	for _, w := range watches {
		prefix := "sz"
		if w.Exchange == "SH" || strings.HasPrefix(w.Code, "5") {
			prefix = "sh"
		}
		codes = append(codes, prefix+w.Code)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://qt.gtimg.cn/q="+strings.Join(codes, ","), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	out := make(map[string]txQuote)
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.Split(line, "~")
		if len(parts) < 46 {
			continue
		}
		code := strings.TrimSpace(parts[2])
		cl, _ := strconv.ParseFloat(parts[3], 64)
		toWan, _ := strconv.ParseFloat(parts[37], 64)
		mc, _ := strconv.ParseFloat(parts[45], 64)
		qDate := ""
		if len(parts) > 30 {
			qDate = normalizeQuoteDate(parts[30])
		}
		if code != "" && cl > 0 {
			out[code] = txQuote{Close: cl, TurnoverRMB: toWan * 10000.0, MktCapYi: mc, QuoteDate: qDate}
		}
	}
	return out, nil
}

func (c *CNCollector) fetchSSEScaleMapByDate(ctx context.Context, statDate string) (map[string]float64, string, error) {
	u := "https://query.sse.com.cn/commonQuery.do?sqlId=COMMON_SSE_ZQPZ_ETFZL_XXPL_ETFGM_SEARCH_L&isPagination=true&pageHelp.pageSize=2000&pageHelp.pageNo=1"
	if strings.TrimSpace(statDate) != "" {
		u += "&STAT_DATE=" + url.QueryEscape(strings.TrimSpace(statDate))
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Referer", "https://www.sse.com.cn/")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	var payload struct {
		Result []struct {
			StatDate string `json:"STAT_DATE"`
			SecCode  string `json:"SEC_CODE"`
			TotVol   string `json:"TOT_VOL"` // 单位：万份
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&payload); err != nil {
		return nil, "", err
	}
	out := make(map[string]float64, len(payload.Result))
	resolvedDate := ""
	for _, r := range payload.Result {
		if r.StatDate > resolvedDate {
			resolvedDate = r.StatDate
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(r.TotVol), 64)
		if err == nil && v > 0 {
			out[strings.TrimSpace(r.SecCode)] = v * 10000.0
		}
	}
	return out, resolvedDate, nil
}

// isActiveIntradayRow 仅跳过处于当前开盘交易时段内的今日盘中占位行；非交易时段或历史遗留盘中行均需正常官方清算。
func isActiveIntradayRow(row CNETFDaily, todayBJ string, marketOpen bool) bool {
	return row.IsIntraday && row.TradeDate == todayBJ && marketOpen
}

// backfillSSEHistoricalShares 按交易日回填沪市 ETF 自 sinceDate 起的官方精确每日份额与净申赎流向。
func (c *CNCollector) backfillSSEHistoricalShares(ctx context.Context, watches []WatchItem, sinceDate string) {
	nowBJ := time.Now().In(shanghaiTZ)
	todayBJ := nowBJ.Format("2006-01-02")
	_, marketOpen := ElapsedCNTradingMinutes(nowBJ)

	var shWatches []WatchItem
	for _, w := range watches {
		if w.Exchange == "SH" || strings.HasPrefix(w.Code, "5") {
			shWatches = append(shWatches, w)
		}
	}
	if len(shWatches) == 0 {
		return
	}

	// 汇总全部沪市 ETF 缺失官方份额的交易日，避免只盯一只样本漏补
	needSet := map[string]bool{}
	for _, w := range shWatches {
		series, err := c.repo.GetCNETFSeries(ctx, w.Code, 95)
		if err != nil {
			continue
		}
		for _, d := range series {
			if isActiveIntradayRow(d, todayBJ, marketOpen) || (sinceDate != "" && d.TradeDate < sinceDate) {
				continue
			}
			if !strings.Contains(d.SourceNote, "上交所官方") {
				needSet[d.TradeDate] = true
			}
		}
	}
	needDates := make([]string, 0, len(needSet))
	for dt := range needSet {
		needDates = append(needDates, dt)
	}
	sort.Strings(needDates)
	if len(needDates) == 0 {
		return
	}

	log.Printf("[capital:cn] backfilling SSE official daily shares for %d trading days since %s...", len(needDates), sinceDate)
	dateShares := make(map[string]map[string]float64, len(needDates))
	for _, dt := range needDates {
		if ctx.Err() != nil {
			return
		}
		m, _, err := c.fetchSSEScaleMapByDate(ctx, dt)
		if err == nil && len(m) > 0 {
			dateShares[dt] = m
		}
		time.Sleep(180 * time.Millisecond)
	}
	if len(dateShares) == 0 {
		return
	}

	for _, w := range shWatches {
		series, err := c.repo.GetCNETFSeries(ctx, w.Code, 95)
		if err != nil || len(series) < 2 {
			continue
		}
		// 先填补每日官方总份额
		touched := false
		for i := range series {
			if isActiveIntradayRow(series[i], todayBJ, marketOpen) {
				continue
			}
			if m, ok := dateShares[series[i].TradeDate]; ok {
				if sh, exists := m[w.Code]; exists && sh > 0 {
					series[i].TotalShares = sh
					series[i].PrimaryShares = sh
					series[i].IsIntraday = false
					series[i].VerifyStatus = "VERIFIED"
					series[i].SourceNote = "上交所官方历史每日份额"
					touched = true
				}
			}
		}
		if !touched {
			continue
		}
		// 从基准日之后逐日精确重算 ΔS(t)、Flow_ETF(t) 及两阶段量比定性
		var updates []CNETFDaily
		for i := 1; i < len(series); i++ {
			if isActiveIntradayRow(series[i], todayBJ, marketOpen) {
				continue
			}
			if series[i].TradeDate < sinceDate {
				if _, ok := dateShares[series[i].TradeDate]; ok {
					updates = append(updates, series[i])
				}
				continue
			}
			prevSh := series[i-1].TotalShares
			curSh := series[i].TotalShares
			if prevSh <= 0 || curSh <= 0 {
				continue
			}
			px := series[i].NAV
			if px <= 0 {
				px = series[i].ClosePrice
			}
			prevPx := series[i-1].NAV
			if prevPx <= 0 {
				prevPx = series[i-1].ClosePrice
			}
			if !isLikelySplitOrCorrupt(prevSh, curSh, prevPx, px) {
				series[i].ShareDelta = curSh - prevSh
				series[i].NetFlowRMB = (series[i].ShareDelta * px) / 1e8
			}
			var prevT []float64
			for j := maxInt(0, i-20); j < i; j++ {
				prevT = append(prevT, series[j].TurnoverRMB)
			}
			series[i].VolRatio20 = ComputeVolRatio20(series[i].TurnoverRMB, prevT, 240)
			series[i].VolumeSignal = ClassifyVolumeSignal(series[i].VolRatio20, series[i].NetFlowRMB, false)
			updates = append(updates, series[i])
		}
		if len(updates) > 0 {
			_ = c.repo.UpsertCNETFDailyBatch(ctx, updates)
		}
	}
}

func (c *CNCollector) fetchBatchLatestNAV(ctx context.Context, targetDate string) (map[string]float64, string) {
	dt := targetDate
	if dt == "" {
		dt = time.Now().In(shanghaiTZ).Format("2006-01-02")
	}
	// 仅查询精确 targetDate；若当日 Tushare 尚未公布净值则直接返回空，回退东财 lsjz，绝不拿昨日 navDate 覆盖今日份额日
	if m, err := c.ts.FetchFundNAVByDate(ctx, dt); err == nil && len(m) > 0 {
		return m, dt
	}
	return nil, ""
}

func (c *CNCollector) fetchLatestNAV(ctx context.Context, code string) (float64, string) {
	u := fmt.Sprintf("https://api.fund.eastmoney.com/f10/lsjz?fundCode=%s&pageIndex=1&pageSize=2", code)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Referer", "https://fundf10.eastmoney.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	var payload struct {
		Data struct {
			List []struct {
				FSRQ string `json:"FSRQ"`
				DWJZ string `json:"DWJZ"`
			} `json:"LSJZList"`
		} `json:"Data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&payload); err != nil || len(payload.Data.List) == 0 {
		return 0, ""
	}
	nav, _ := strconv.ParseFloat(payload.Data.List[0].DWJZ, 64)
	return nav, payload.Data.List[0].FSRQ
}

// backfillHistory 回填近 95 个交易日的净值、成交额基线（已存在官方份额的日期不会被覆盖）。
func (c *CNCollector) backfillHistory(ctx context.Context, w WatchItem) error {
	existing, _ := c.repo.GetCNETFSeries(ctx, w.Code, 110)
	hasDate := make(map[string]bool, len(existing))
	for _, d := range existing {
		hasDate[d.TradeDate] = true
	}

	// 1. 拉取近 95 日官方净值
	navMap := map[string]float64{}
	uNav := fmt.Sprintf("https://api.fund.eastmoney.com/f10/lsjz?fundCode=%s&pageIndex=1&pageSize=95", w.Code)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, uNav, nil)
	req.Header.Set("Referer", "https://fundf10.eastmoney.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if resp, err := c.http.Do(req); err == nil {
		var p struct {
			Data struct {
				List []struct {
					FSRQ string `json:"FSRQ"`
					DWJZ string `json:"DWJZ"`
				} `json:"LSJZList"`
			} `json:"Data"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&p) == nil {
			for _, it := range p.Data.List {
				if v, err := strconv.ParseFloat(it.DWJZ, 64); err == nil && v > 0 {
					navMap[it.FSRQ] = v
				}
			}
		}
		resp.Body.Close()
	}

	// 2. 拉取近 60 日 K 线（收盘价与成交额）
	prefix := "0"
	if w.Exchange == "SH" || strings.HasPrefix(w.Code, "5") {
		prefix = "1"
	}
	uKline := fmt.Sprintf("https://push2his.eastmoney.com/api/qt/stock/kline/get?secid=%s.%s&fields1=f1,f2,f3&fields2=f51,f53,f57&klt=101&fqt=0&end=20500101&lmt=95", prefix, w.Code)
	kReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, uKline, nil)
	kReq.Header.Set("User-Agent", "Mozilla/5.0")
	type kRow struct {
		Date     string
		Close    float64
		Turnover float64
	}
	var klines []kRow
	if resp, err := c.http.Do(kReq); err == nil {
		var kp struct {
			Data struct {
				Klines []string `json:"klines"`
			} `json:"data"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&kp) == nil {
			for _, line := range kp.Data.Klines {
				parts := strings.Split(line, ",")
				if len(parts) < 3 {
					continue
				}
				cl, _ := strconv.ParseFloat(parts[1], 64)
				to, _ := strconv.ParseFloat(parts[2], 64)
				klines = append(klines, kRow{Date: parts[0], Close: cl, Turnover: to})
			}
		}
		resp.Body.Close()
	}
	if len(klines) == 0 {
		return nil
	}

	sort.Slice(klines, func(i, j int) bool { return klines[i].Date < klines[j].Date })

	var batch []CNETFDaily
	for i, k := range klines {
		if hasDate[k.Date] {
			continue
		}
		nav := navMap[k.Date]
		if nav <= 0 {
			nav = k.Close
		}
		var prevT []float64
		for j := maxInt(0, i-20); j < i; j++ {
			prevT = append(prevT, klines[j].Turnover)
		}
		vr := ComputeVolRatio20(k.Turnover, prevT, 240)
		batch = append(batch, CNETFDaily{
			Code:          w.Code,
			TradeDate:     k.Date,
			TotalShares:   0,
			ShareDelta:    0,
			NAV:           nav,
			ClosePrice:    k.Close,
			TurnoverRMB:   k.Turnover,
			NetFlowRMB:    0,
			VolRatio20:    vr,
			VolumeSignal:  ClassifyVolumeSignal(vr, 0, false),
			IsIntraday:    false,
			VerifyStatus:  "SINGLE_SOURCE",
			SourceNote:    "历史净值与成交额基线（份额待官方披露后精确回填，占位不写入今日规模）",
			PrimaryShares: 0,
		})
	}
	return c.repo.UpsertCNETFDailyBatch(ctx, batch)
}

// backfillTushareHistoricalShares 利用 Tushare Pro fund_share 补齐深交所（及沪市三源核验）自 sinceDate 起的全部历史每日份额与净申赎。
// 日常增量缺失 1~5 个交易日时，改用按 trade_date 全市场批量接口，将 26 次请求压至 1~2 次。
func (c *CNCollector) backfillTushareHistoricalShares(ctx context.Context, watches []WatchItem, sinceDate string) {
	if !c.ts.Enabled() {
		return
	}
	nowBJ := time.Now().In(shanghaiTZ)
	todayBJ := nowBJ.Format("2006-01-02")
	_, marketOpen := ElapsedCNTradingMinutes(nowBJ)
	endDate := todayBJ
	startPull := "2026-10-20"
	if t, err := time.Parse("2006-01-02", sinceDate); err == nil {
		startPull = t.AddDate(0, 0, -12).Format("2006-01-02")
	}

	type watchSeries struct {
		w            WatchItem
		series       []CNETFDaily
		missingDates []string
	}
	batchDateSet := map[string]bool{}
	var batchWatches []watchSeries
	var fullBackfill []watchSeries

	for _, w := range watches {
		series, err := c.repo.GetCNETFSeries(ctx, w.Code, 95)
		if err != nil || len(series) < 2 {
			continue
		}
		isSZ := w.Exchange == "SZ" || !strings.HasPrefix(w.Code, "5")
		var missing []string
		for _, d := range series {
			if isActiveIntradayRow(d, todayBJ, marketOpen) || d.TradeDate < sinceDate {
				continue
			}
			alreadyChecked := strings.Contains(d.SourceNote, "Tushare Pro") ||
				(!isSZ && strings.Contains(d.SourceNote, "上交所官方") && d.BackupShares > 0)
			if !alreadyChecked || d.TotalShares <= 0 {
				missing = append(missing, d.TradeDate)
			}
		}
		if len(missing) == 0 {
			continue
		}
		if len(missing) <= 5 {
			for _, dt := range missing {
				batchDateSet[dt] = true
			}
			batchWatches = append(batchWatches, watchSeries{w: w, series: series, missingDates: missing})
		} else {
			fullBackfill = append(fullBackfill, watchSeries{w: w, series: series})
		}
	}

	// 1. 增量日批量路径：按交易日全市场一次拉取全部 ETF 份额
	if len(batchDateSet) > 0 {
		dates := make([]string, 0, len(batchDateSet))
		for dt := range batchDateSet {
			dates = append(dates, dt)
		}
		sort.Strings(dates)
		byDateShares := make(map[string]map[string]float64, len(dates))
		for _, dt := range dates {
			if ctx.Err() != nil {
				return
			}
			if m, err := c.ts.FetchFundShareByDate(ctx, dt); err == nil && len(m) > 0 {
				byDateShares[dt] = m
			}
		}
		if len(byDateShares) > 0 {
			for _, ws := range batchWatches {
				tsCode := toTSCode(ws.w.Code, ws.w.Exchange)
				isSZ := ws.w.Exchange == "SZ" || !strings.HasPrefix(ws.w.Code, "5")
				missSet := make(map[string]bool, len(ws.missingDates))
				for _, dt := range ws.missingDates {
					missSet[dt] = true
				}
				minDate := ""
				needsFull := false
				for i := range ws.series {
					dt := ws.series[i].TradeDate
					if isActiveIntradayRow(ws.series[i], todayBJ, marketOpen) || !missSet[dt] {
						continue
					}
					if tsSh := byDateShares[dt][tsCode]; tsSh > 0 {
						if applyTushareShareRow(&ws.series[i], isSZ, tsSh, nil) && minDate == "" {
							minDate = dt
						}
					} else if isSZ && dt < endDate && len(byDateShares[dt]) > 0 {
						// Tushare 无变动日不重复上报，转入单只区间回填以沿用最近已知份额基线
						needsFull = true
					}
				}
				if minDate != "" {
					if updates := recomputeCNETFSeriesMetrics(ws.series, minDate); len(updates) > 0 {
						_ = c.repo.UpsertCNETFDailyBatch(ctx, updates)
					}
				}
				if needsFull {
					fullBackfill = append(fullBackfill, watchSeries{w: ws.w, series: ws.series})
				}
			}
		}
	}

	if len(fullBackfill) == 0 {
		return
	}

	// 2. 新标的首次/深缺口全量回填路径：按单只 ETF 区间拉取 90+ 天份额
	log.Printf("[capital:cn] backfilling full Tushare fund_share history for %d ETFs since %s...", len(fullBackfill), sinceDate)
	for idx, ws := range fullBackfill {
		if ctx.Err() != nil {
			return
		}
		w := ws.w
		series := ws.series
		tsCode := toTSCode(w.Code, w.Exchange)
		c.report(55+(idx*30)/maxInt(1, len(fullBackfill)), 100, fmt.Sprintf("Tushare fund_share %s (%d/%d)", tsCode, idx+1, len(fullBackfill)))
		shareMap, err := c.ts.FetchFundShare(ctx, tsCode, startPull, endDate)
		if err != nil {
			log.Printf("[capital:cn] tushare fund_share %s warn: %v", tsCode, err)
			continue
		}
		if len(shareMap) == 0 {
			continue
		}

		var navBackup map[string]float64
		for _, d := range series {
			if d.TradeDate >= startPull && d.NAV <= 0 {
				navBackup, _ = c.ts.FetchFundNAV(ctx, tsCode, startPull, endDate)
				break
			}
		}

		var sortedTSDates []string
		for dt := range shareMap {
			sortedTSDates = append(sortedTSDates, dt)
		}
		sort.Strings(sortedTSDates)

		isSZ := w.Exchange == "SZ" || !strings.HasPrefix(w.Code, "5")
		touched := false
		for i := range series {
			if isActiveIntradayRow(series[i], todayBJ, marketOpen) || series[i].TradeDate < startPull {
				continue
			}
			tsSh, ok := lookupTushareShare(sortedTSDates, shareMap, series[i].TradeDate)
			if !ok {
				continue
			}
			if applyTushareShareRow(&series[i], isSZ, tsSh, navBackup) {
				touched = true
			}
		}
		if !touched {
			continue
		}
		if updates := recomputeCNETFSeriesMetrics(series, startPull); len(updates) > 0 {
			_ = c.repo.UpsertCNETFDailyBatch(ctx, updates)
		}
		time.Sleep(180 * time.Millisecond)
	}
}

func applyTushareShareRow(row *CNETFDaily, isSZ bool, tsSh float64, navBackup map[string]float64) bool {
	if navBackup != nil && row.NAV <= 0 {
		if nv := navBackup[row.TradeDate]; nv > 0 {
			row.NAV = nv
		}
	}
	hasSSEOfficial := !isSZ && strings.Contains(row.SourceNote, "上交所官方") && row.TotalShares > 0
	if hasSSEOfficial {
		diff := math.Abs(row.TotalShares-tsSh) / row.TotalShares
		row.BackupShares = tsSh
		if diff <= 0.005 {
			row.IsIntraday = false
			row.VerifyStatus = "VERIFIED"
			row.SourceNote = "上交所官方 + Tushare Pro 三源核验通过"
			return true
		}
		return false
	}
	row.IsIntraday = false
	row.TotalShares = tsSh
	row.PrimaryShares = tsSh
	row.VerifyStatus = "VERIFIED"
	row.SourceNote = "Tushare Pro fund_share 官方历史份额"
	return true
}

func recomputeCNETFSeriesMetrics(series []CNETFDaily, minDate string) []CNETFDaily {
	var updates []CNETFDaily
	for i := 0; i < len(series); i++ {
		if series[i].IsIntraday || series[i].TradeDate < minDate {
			continue
		}
		if i > 0 {
			prevSh := series[i-1].TotalShares
			curSh := series[i].TotalShares
			if prevSh > 0 && curSh > 0 {
				px := series[i].NAV
				if px <= 0 {
					px = series[i].ClosePrice
				}
				prevPx := series[i-1].NAV
				if prevPx <= 0 {
					prevPx = series[i-1].ClosePrice
				}
				if !isLikelySplitOrCorrupt(prevSh, curSh, prevPx, px) {
					series[i].ShareDelta = curSh - prevSh
					series[i].NetFlowRMB = (series[i].ShareDelta * px) / 1e8
				}
			}
			var prevT []float64
			for j := maxInt(0, i-20); j < i; j++ {
				prevT = append(prevT, series[j].TurnoverRMB)
			}
			series[i].VolRatio20 = ComputeVolRatio20(series[i].TurnoverRMB, prevT, 240)
			series[i].VolumeSignal = ClassifyVolumeSignal(series[i].VolRatio20, series[i].NetFlowRMB, false)
		}
		updates = append(updates, series[i])
	}
	return updates
}

var reCyrjgRow = regexp.MustCompile(`<tr><td>(\d{4}-\d{2}-\d{2})</td><td[^>]*>([^<]*)</td><td[^>]*>([^<]*)</td><td[^>]*>([^<]*)</td><td[^>]*>([^<]*)</td></tr>`)

// syncInstitutionalHolders 抓取每只 ETF 最新官方定期报告（中报/年报）的机构持仓结构，7 天内已刷新过的标的自动跳过。
func (c *CNCollector) syncInstitutionalHolders(ctx context.Context, watches []WatchItem) {
	lastUpdated, _ := c.repo.GetCNETFHolderLatestUpdatedAt(ctx)
	nowTS := time.Now().Unix()
	for idx, w := range watches {
		if ctx.Err() != nil {
			return
		}
		if ts := lastUpdated[w.Code]; ts > 0 && nowTS-ts < 7*24*3600 {
			continue
		}
		c.report(85+(idx*14)/maxInt(1, len(watches)), 100, fmt.Sprintf("同步机构占比 %s (%d/%d)", w.Code, idx+1, len(watches)))
		u := fmt.Sprintf("https://fundf10.eastmoney.com/FundArchivesDatas.aspx?type=cyrjg&code=%s", w.Code)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		req.Header.Set("Referer", "https://fundf10.eastmoney.com/")
		req.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err := c.http.Do(req)
		if err != nil {
			c.syncInstitutionalHolderSinaFallback(ctx, w.Code)
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		resp.Body.Close()

		matches := reCyrjgRow.FindAllStringSubmatch(string(raw), 2)
		if len(matches) == 0 {
			c.syncInstitutionalHolderSinaFallback(ctx, w.Code)
			continue
		}
		srcURL := fmt.Sprintf("https://fundf10.eastmoney.com/cyrjg_%s.html", w.Code)
		for _, m := range matches {
			repDate := strings.TrimSpace(m[1])
			instPct, err1 := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(m[2]), "%"), 64)
			totSharesYi, err2 := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(m[5]), ",", ""), 64)
			if err1 != nil || instPct <= 0 {
				continue
			}
			repType := "年报机构结构"
			if strings.HasSuffix(repDate, "-06-30") {
				repType = "中报机构结构"
			}
			sharesHeld := 0.0
			if err2 == nil && totSharesYi > 0 {
				sharesHeld = totSharesYi * 1e8 * (instPct / 100.0)
			}
			repNAV := c.fetchHistoricalNAVOnOrBefore(ctx, w.Code, w.Exchange, repDate)
			filingValYi := 0.0
			if sharesHeld > 0 && repNAV > 0 {
				filingValYi = (sharesHeld * repNAV) / 1e8
			}
			_ = c.repo.UpsertCNETFHolder(ctx, CNETFHolder{
				Code:          w.Code,
				ReportDate:    repDate,
				ReportType:    repType,
				HolderName:    "机构投资者合计（定期报告官方披露）",
				SharesHeld:    sharesHeld,
				HoldRatioPct:  instPct,
				FilingValueYi: filingValYi,
				SourceURL:     srcURL,
			})
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (c *CNCollector) syncInstitutionalHolderSinaFallback(ctx context.Context, code string) {
	u := fmt.Sprintf("https://stock.finance.sina.com.cn/fundInfo/api/openapi.php/FundPageInfoService.tabcyrjg?symbol=%s", code)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Referer", "https://finance.sina.com.cn/")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var p struct {
		Result struct {
			Data struct {
				CYRInfo struct {
					BDRQ   string `json:"bdrq"`
					JGCYBL string `json:"jgcybl"`
					JGCYFE string `json:"jgcyfe"`
				} `json:"CYRInfo"`
			} `json:"data"`
		} `json:"result"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&p) != nil {
		return
	}
	pct, err := strconv.ParseFloat(strings.TrimSpace(p.Result.Data.CYRInfo.JGCYBL), 64)
	if err != nil || pct <= 0 {
		return
	}
	sh, _ := strconv.ParseFloat(strings.TrimSpace(p.Result.Data.CYRInfo.JGCYFE), 64)
	repDate := normalizeQuoteDate(p.Result.Data.CYRInfo.BDRQ)
	if repDate == "" {
		return
	}
	repType := "年报机构结构"
	if strings.HasSuffix(repDate, "-06-30") {
		repType = "中报机构结构"
	}
	repNAV := c.fetchHistoricalNAVOnOrBefore(ctx, code, "", repDate)
	filingValYi := 0.0
	if sh > 0 && repNAV > 0 {
		filingValYi = (sh * repNAV) / 1e8
	}
	_ = c.repo.UpsertCNETFHolder(ctx, CNETFHolder{
		Code:          code,
		ReportDate:    repDate,
		ReportType:    repType,
		HolderName:    "机构投资者合计（定期报告官方披露）",
		SharesHeld:    sh,
		HoldRatioPct:  pct,
		FilingValueYi: filingValYi,
		SourceURL:     fmt.Sprintf("https://finance.sina.com.cn/fund/quotes/%s/bc.shtml", code),
	})
}

// fetchHistoricalNAVOnOrBefore 获取指定报告期末日（或之前最近交易日）的官方单位净值，用于精确计算报告期末持仓市值。
func (c *CNCollector) fetchHistoricalNAVOnOrBefore(ctx context.Context, code, exchange, targetDate string) float64 {
	t, err := time.Parse("2006-01-02", targetDate)
	if err != nil {
		return 0
	}
	startStr := t.AddDate(0, 0, -10).Format("2006-01-02")
	// 1. 优先 Tushare Pro fund_nav
	if c.ts.Enabled() {
		if m, err := c.ts.FetchFundNAV(ctx, toTSCode(code, exchange), startStr, targetDate); err == nil && len(m) > 0 {
			bestDate := ""
			bestNAV := 0.0
			for dt, nv := range m {
				if dt <= targetDate && dt > bestDate && nv > 0 {
					bestDate = dt
					bestNAV = nv
				}
			}
			if bestNAV > 0 {
				return bestNAV
			}
		}
	}
	// 2. 备用：东财官方净值库按日期区间查询
	u := fmt.Sprintf("https://api.fund.eastmoney.com/f10/lsjz?fundCode=%s&pageIndex=1&pageSize=10&startDate=%s&endDate=%s", code, startStr, targetDate)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Referer", "https://fundf10.eastmoney.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var p struct {
		Data struct {
			List []struct {
				FSRQ string `json:"FSRQ"`
				DWJZ string `json:"DWJZ"`
			} `json:"LSJZList"`
		} `json:"Data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&p) == nil && len(p.Data.List) > 0 {
		if v, err := strconv.ParseFloat(p.Data.List[0].DWJZ, 64); err == nil && v > 0 {
			return v
		}
	}
	return 0
}

func eastmoneyQuoteDate(v any) string {
	ts := int64(toFloat(v))
	if ts <= 0 {
		return ""
	}
	if ts > 1e12 {
		ts = ts / 1000
	}
	return time.Unix(ts, 0).In(shanghaiTZ).Format("2006-01-02")
}

func lookupTushareShare(sortedDates []string, shareMap map[string]float64, dt string) (float64, bool) {
	if len(sortedDates) == 0 || dt > sortedDates[len(sortedDates)-1] {
		return 0, false
	}
	if v, ok := shareMap[dt]; ok && v > 0 {
		return v, true
	}
	last := 0.0
	for _, d := range sortedDates {
		if d <= dt {
			last = shareMap[d]
		} else {
			break
		}
	}
	return last, last > 0
}

func normalizeQuoteDate(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.NewReplacer("/", "-", ".", "-").Replace(s)
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	if len(s) >= 8 {
		allDigits := true
		for i := 0; i < 8; i++ {
			if s[i] < '0' || s[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return s[:4] + "-" + s[4:6] + "-" + s[6:8]
		}
	}
	return ""
}
