package capital

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata"
)

const (
	CNEdgeIntradayFreshWindow = 5 * time.Minute
	CNEdgeEODFreshWindow      = 30 * time.Minute
	settingEdgeCNIntradayTS   = "cap_edge_cn_intraday_ts"
	settingEdgeCNEODTS        = "cap_edge_cn_eod_ts"
)

var newYorkTZ = loadNewYorkTZ()

func loadNewYorkTZ() *time.Location {
	if loc, err := time.LoadLocation("America/New_York"); err == nil {
		return loc
	}
	return time.FixedZone("America/New_York", -5*3600)
}

func isWeekday(t time.Time) bool {
	wd := t.Weekday()
	return wd != time.Saturday && wd != time.Sunday
}

// ProgressFunc 用于采集器向调度引擎上报细粒度同步进度。
type ProgressFunc func(cur, total int, stage string)

// SyncProgress 描述单个市场当前或最近一次后台同步任务的实时进度。
type SyncProgress struct {
	Market     string `json:"market"`
	Running    bool   `json:"running"`
	Stage      string `json:"stage"`
	Current    int    `json:"current"`
	Total      int    `json:"total"`
	Percent    int    `json:"percent"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
	Error      string `json:"error"`
}

// Engine 统筹三地及加密市场资金流向采集调度（首次冷启动自动回填 + 日常盘中/盘后与 24/7 错峰调度）。
type Engine struct {
	Repo   *Repo
	CN     *CNCollector
	US     *USCollector
	HK     *HKCollector
	Crypto *CryptoCollector

	syncMu     sync.Mutex
	cryptoBusy atomic.Bool
	progMu     sync.RWMutex
	progress   map[string]*SyncProgress
	ctxMu      sync.RWMutex
	baseCtx    context.Context
	edgeMu     sync.RWMutex
	region     string
	lastCNIntradayEdgeAt int64
	lastCNEODEdgeAt      int64
	lastIntradaySkipLog  int64
	wg         sync.WaitGroup
}

// SetRegion records the node's configured region code (e.g. "cn", "us", "auto").
func (e *Engine) SetRegion(region string) {
	e.edgeMu.Lock()
	e.region = strings.ToLower(strings.TrimSpace(region))
	e.edgeMu.Unlock()
}

func (e *Engine) isCNRegion() bool {
	e.edgeMu.RLock()
	r := e.region
	e.edgeMu.RUnlock()
	return r == "cn"
}

func (e *Engine) loadEdgeTimestamps(ctx context.Context) {
	if e.Repo == nil || e.Repo.st == nil {
		return
	}
	var intraTS, eodTS int64
	if raw, err := e.Repo.st.GetSetting(ctx, settingEdgeCNIntradayTS); err == nil {
		intraTS, _ = strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	}
	if raw, err := e.Repo.st.GetSetting(ctx, settingEdgeCNEODTS); err == nil {
		eodTS, _ = strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	}
	e.edgeMu.Lock()
	if intraTS > e.lastCNIntradayEdgeAt {
		e.lastCNIntradayEdgeAt = intraTS
	}
	if eodTS > e.lastCNEODEdgeAt {
		e.lastCNEODEdgeAt = eodTS
	}
	e.edgeMu.Unlock()
}

// MarkCNEdgeActivity updates edge-worker freshness timestamps in memory and persists them in settings.
func (e *Engine) MarkCNEdgeActivity(ctx context.Context, mode string, at time.Time) {
	ts := at.Unix()
	e.edgeMu.Lock()
	var key string
	switch mode {
	case "eod":
		if ts > e.lastCNEODEdgeAt {
			e.lastCNEODEdgeAt = ts
		}
		key = settingEdgeCNEODTS
	default:
		if ts > e.lastCNIntradayEdgeAt {
			e.lastCNIntradayEdgeAt = ts
		}
		key = settingEdgeCNIntradayTS
	}
	e.edgeMu.Unlock()
	if e.Repo != nil && e.Repo.st != nil && !e.Repo.st.IsReadOnly() {
		_ = e.Repo.st.SetSetting(ctx, key, strconv.FormatInt(ts, 10))
	}
}

// IsCNEdgeIntradayFresh reports whether CN edge intraday data arrived within CNEdgeIntradayFreshWindow.
func (e *Engine) IsCNEdgeIntradayFresh(now time.Time) bool {
	e.edgeMu.RLock()
	last := e.lastCNIntradayEdgeAt
	e.edgeMu.RUnlock()
	if last <= 0 {
		return false
	}
	age := now.Sub(time.Unix(last, 0))
	return age >= -time.Minute && age <= CNEdgeIntradayFreshWindow
}

// IsCNEdgeEODFresh reports whether CN edge EOD data arrived within CNEdgeEODFreshWindow.
func (e *Engine) IsCNEdgeEODFresh(now time.Time) bool {
	e.edgeMu.RLock()
	last := e.lastCNEODEdgeAt
	e.edgeMu.RUnlock()
	if last <= 0 {
		return false
	}
	age := now.Sub(time.Unix(last, 0))
	return age >= -time.Minute && age <= CNEdgeEODFreshWindow
}

// IngestCNPayload stores batched CN ETF data from an edge-worker, guards settled rows, and runs alerts.
func (e *Engine) IngestCNPayload(ctx context.Context, p CNIngestPayload) (int, int, int, error) {
	if e.Repo == nil {
		return 0, 0, 0, fmt.Errorf("capital repo unavailable")
	}
	mode := strings.ToLower(strings.TrimSpace(p.Mode))
	if mode == "" {
		mode = "intraday"
	}
	if mode != "intraday" && mode != "eod" {
		return 0, 0, 0, fmt.Errorf("invalid mode %q (want intraday or eod)", p.Mode)
	}

	var validBuckets []CNIntradayBucket
	for _, b := range p.Buckets {
		b.Code = strings.TrimSpace(b.Code)
		b.TradeDate = strings.TrimSpace(b.TradeDate)
		if b.Code == "" || b.TradeDate == "" || b.BucketMin <= 0 || b.BucketMin > 240 {
			continue
		}
		validBuckets = append(validBuckets, b)
	}
	if len(validBuckets) > 0 {
		if err := e.Repo.UpsertCNIntradayBucketsBatch(ctx, validBuckets); err != nil {
			return 0, 0, 0, err
		}
	}

	var validDaily []CNETFDaily
	for _, d := range p.DailyRows {
		d.Code = strings.TrimSpace(d.Code)
		d.TradeDate = strings.TrimSpace(d.TradeDate)
		if d.Code == "" || d.TradeDate == "" {
			continue
		}
		if mode == "intraday" {
			d.IsIntraday = true
		}
		validDaily = append(validDaily, d)
	}
	if len(validDaily) > 0 {
		preserveSettled := mode == "intraday"
		if err := e.Repo.upsertCNETFDailyBatch(ctx, validDaily, preserveSettled); err != nil {
			return 0, len(validBuckets), 0, err
		}
	}

	acceptedHolders := 0
	if mode == "eod" && len(p.Holders) > 0 {
		var validHolders []CNETFHolder
		for _, h := range p.Holders {
			h.Code = strings.TrimSpace(h.Code)
			h.ReportDate = strings.TrimSpace(h.ReportDate)
			h.HolderName = strings.TrimSpace(h.HolderName)
			if h.Code == "" || h.ReportDate == "" || h.HolderName == "" {
				continue
			}
			validHolders = append(validHolders, h)
		}
		if len(validHolders) > 0 {
			if err := e.Repo.UpsertCNETFHoldersBatch(ctx, validHolders); err != nil {
				return len(validDaily), len(validBuckets), 0, err
			}
			acceptedHolders = len(validHolders)
		}
	}

	now := time.Now()
	e.MarkCNEdgeActivity(ctx, mode, now)

	if mode == "intraday" && len(validDaily) > 0 && e.CN != nil && e.CN.onAlert != nil {
		e.evalIntradayEdgeAlerts(ctx, validDaily, validBuckets)
	}
	if mode == "eod" {
		if p.FinalBatch || strings.TrimSpace(p.DataAsOf) != "" {
			srcLabel := strings.TrimSpace(p.SourceLabel)
			if srcLabel == "" {
				srcLabel = "CN Edge · 上交所/东财/腾讯 + Tushare Pro"
			}
			cnt := p.ItemCount
			if cnt <= 0 {
				cnt = len(validDaily)
			}
			e.Repo.SetSyncStatus(ctx, SyncStatus{
				Market:      "cn_etf",
				Status:      "ok",
				DataAsOf:    strings.TrimSpace(p.DataAsOf),
				ItemCount:   cnt,
				SourceLabel: srcLabel,
			})
		}
		if p.FinalBatch && e.CN != nil {
			todayBJ := now.In(shanghaiTZ).Format("2006-01-02")
			if p.DataAsOf == "" || p.DataAsOf == todayBJ {
				e.CN.maybeEmitEODSummaryAlert(ctx, todayBJ)
			}
		}
	}
	return len(validDaily), len(validBuckets), acceptedHolders, nil
}

func (e *Engine) evalIntradayEdgeAlerts(ctx context.Context, rows []CNETFDaily, buckets []CNIntradayBucket) {
	watches, err := e.Repo.ListWatchlist(ctx, "cn_etf")
	if err != nil {
		return
	}
	wmap := make(map[string]WatchItem, len(watches))
	for _, w := range watches {
		wmap[w.Code] = w
	}
	bmap := make(map[string]CNIntradayBucket, len(buckets))
	for _, b := range buckets {
		key := b.Code + "|" + b.TradeDate
		if cur, ok := bmap[key]; !ok || b.BucketMin >= cur.BucketMin {
			bmap[key] = b
		}
	}
	for _, row := range rows {
		w, ok := wmap[row.Code]
		if !ok || !IsCoreBroadIndexETF(w.Category) {
			continue
		}
		existing, _ := e.Repo.GetCNETFSeries(ctx, w.Code, 25)
		var prevTurnovers []float64
		for _, ex := range existing {
			if ex.TradeDate < row.TradeDate && ex.TurnoverRMB > 0 {
				prevTurnovers = append(prevTurnovers, ex.TurnoverRMB)
			}
		}
		if len(prevTurnovers) > 20 {
			prevTurnovers = prevTurnovers[len(prevTurnovers)-20:]
		}
		avgDaily := avgPositive(prevTurnovers)
		ratioMode := "u_curve_fallback"
		sampleDays := len(prevTurnovers)
		if strings.Contains(row.SourceNote, "历史同期") {
			ratioMode = "same_time_hist"
		}
		e.CN.maybeEmitIntradayAlert(ctx, w, row, avgDaily, ratioMode, sampleDays)
		if b, hasB := bmap[row.Code+"|"+row.TradeDate]; hasB && b.BarTurnoverRMB >= 3e8 {
			hist, _ := e.Repo.GetCNIntradayBucketHistory(ctx, w.Code, b.BucketMin, row.TradeDate, 20)
			burstRatio, burstBase, burstDays := Compute5mBurstRatio(b.BarTurnoverRMB, hist)
			if burstDays >= 5 {
				e.CN.maybeEmit5mBurstAlert(ctx, w, row, b, burstRatio, burstBase, burstDays)
			}
		}
	}
}

// Wait blocks until scheduled and manually triggered background sync tasks exit.
func (e *Engine) Wait() {
	e.wg.Wait()
}

func NewEngine(repo *Repo, tushareToken, secUA string) *Engine {
	e := &Engine{
		Repo:     repo,
		CN:       NewCNCollector(repo, tushareToken),
		US:       NewUSCollector(repo, secUA),
		HK:       NewHKCollector(repo),
		Crypto:   NewCryptoCollector(repo),
		progress: make(map[string]*SyncProgress),
	}
	e.CN.onProgress = func(cur, total int, stage string) { e.updateProgress("cn_etf", cur, total, stage) }
	e.US.onProgress = func(cur, total int, stage string) { e.updateProgress("us_13f", cur, total, stage) }
	e.HK.onProgress = func(cur, total int, stage string) { e.updateProgress("hk_flow", cur, total, stage) }
	e.Crypto.onProgress = func(cur, total int, stage string) { e.updateProgress("crypto_flow", cur, total, stage) }
	return e
}

func (e *Engine) SetAlertSink(fn AlertSink) {
	if e.CN != nil {
		e.CN.onAlert = fn
	}
	if e.Crypto != nil {
		e.Crypto.onAlert = fn
	}
}

func (e *Engine) MarkSyncQueued(market string) []string {
	markets := expandMarkets(market)
	now := time.Now().Unix()
	var queued []string
	e.progMu.Lock()
	for _, m := range markets {
		if p, ok := e.progress[m]; ok && p.Running {
			continue
		}
		e.progress[m] = &SyncProgress{
			Market:    m,
			Running:   true,
			Stage:     "任务已排队，准备连接官方数据源...",
			Percent:   2,
			StartedAt: now,
		}
		queued = append(queued, m)
	}
	e.progMu.Unlock()
	return queued
}

func (e *Engine) updateProgress(market string, cur, total int, stage string) {
	e.progMu.Lock()
	p, ok := e.progress[market]
	if !ok {
		p = &SyncProgress{Market: market}
		e.progress[market] = p
	}
	if !p.Running {
		p.Running = true
		p.StartedAt = time.Now().Unix()
		p.FinishedAt = 0
		p.Error = ""
	}
	p.Current = cur
	p.Total = total
	p.Stage = stage
	if total > 0 {
		pct := (cur * 100) / total
		if pct < 5 {
			pct = 5
		}
		if pct > 98 {
			pct = 98
		}
		p.Percent = pct
	}
	e.progMu.Unlock()
}

func (e *Engine) finishProgress(market string, err error) {
	e.progMu.Lock()
	p, ok := e.progress[market]
	if !ok {
		p = &SyncProgress{Market: market}
		e.progress[market] = p
	}
	p.Running = false
	p.FinishedAt = time.Now().Unix()
	if err != nil {
		p.Error = err.Error()
		p.Stage = "同步异常"
	} else {
		p.Error = ""
		p.Percent = 100
		if p.Total > 0 {
			p.Current = p.Total
		}
		p.Stage = "同步完成"
	}
	e.progMu.Unlock()
}

func (e *Engine) SnapshotProgress() map[string]SyncProgress {
	e.progMu.RLock()
	defer e.progMu.RUnlock()
	out := make(map[string]SyncProgress, len(e.progress))
	for k, v := range e.progress {
		out[k] = *v
	}
	return out
}

func expandMarkets(market string) []string {
	switch market {
	case "cn", "cn_etf":
		return []string{"cn_etf"}
	case "us", "us_13f":
		return []string{"us_13f"}
	case "hk", "hk_flow":
		return []string{"hk_flow"}
	case "crypto", "crypto_flow":
		return []string{"crypto_flow"}
	default:
		return []string{"cn_etf", "us_13f", "hk_flow", "crypto_flow"}
	}
}

func (e *Engine) Start(ctx context.Context) {
	e.ctxMu.Lock()
	e.baseCtx = ctx
	e.ctxMu.Unlock()
	e.loadEdgeTimestamps(ctx)

	// 启动后延迟 8 秒后台执行一次首次冷启动回填（若表为空）
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		select {
		case <-ctx.Done():
			return
		case <-time.After(8 * time.Second):
		}
		statuses, _ := e.Repo.ListSyncStatuses(ctx)
		has := map[string]bool{}
		for _, s := range statuses {
			if s.Status == "ok" && s.ItemCount > 0 {
				has[s.Market] = true
			}
		}
		if !has["cn_etf"] && (e.isCNRegion() || !e.IsCNEdgeEODFresh(time.Now())) {
			_ = e.TriggerSync(ctx, "cn")
		}
		if !has["us_13f"] {
			_ = e.TriggerSync(ctx, "us")
		}
		if !has["hk_flow"] {
			_ = e.TriggerSync(ctx, "hk")
		}
		if !has["crypto_flow"] {
			_ = e.TriggerSync(ctx, "crypto")
		}
	}()

	// 定时错峰巡检：A股/港股严格按北京时间(UTC+8)，美股严格按美东时间(America/New_York，自动适配夏/冬令时)
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()
		lastCNSlot := ""
		lastHK := ""
		lastUSSlot := ""
		intradayFails := 0
		cryptoTick := 0
		var intradayCooldownUntil time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				now := time.Now()
				nowBJ := now.In(shanghaiTZ)
				todayBJ := nowBJ.Format("2006-01-02")

				// 1. A股（北京时间，周一至周五）：盘中 09:30-11:30 & 13:00-15:00 每 1 分钟轻量量比观测（非 cn 节点且边缘活跃时跳过）
				if _, intraday := ElapsedCNTradingMinutes(now); intraday {
					if !e.isCNRegion() && e.IsCNEdgeIntradayFresh(now) {
						e.edgeMu.Lock()
						if now.Unix()-e.lastIntradaySkipLog >= 3600 {
							e.lastIntradaySkipLog = now.Unix()
							log.Printf("[capital:cn] skipping local intraday fetch: CN edge-worker is fresh")
						}
						e.edgeMu.Unlock()
					} else if now.After(intradayCooldownUntil) && e.syncMu.TryLock() {
						err := e.CN.SyncAll(ctx, true)
						e.finishProgress("cn_etf", err)
						e.syncMu.Unlock()
						if err != nil {
							intradayFails++
							if intradayFails >= 2 {
								intradayCooldownUntil = now.Add(5 * time.Minute)
							}
						} else {
							intradayFails = 0
						}
					}
				}
				// A股晨间复核与盘后核验：CN 节点准点拉取，海外主节点兜底错后 5 分钟让边缘节点先行上报。
				if isCNEODScheduleWindow(nowBJ, e.isCNRegion()) && lastCNSlot != fmtSlot(todayBJ, nowBJ.Hour()) {
					lastCNSlot = fmtSlot(todayBJ, nowBJ.Hour())
					if !e.isCNRegion() && e.IsCNEdgeEODFresh(now) {
						log.Printf("[capital:cn] skipping local EOD sync (%s): CN edge-worker is fresh", lastCNSlot)
					} else {
						_ = e.TriggerSync(ctx, "cn")
					}
				}
				if isWeekday(nowBJ) {
					// 2. 港股（北京时间，周一至周五）：盘后 20:30 同步南向+CCASS T+2 快照
					if nowBJ.Hour() == 20 && nowBJ.Minute() >= 30 && lastHK != todayBJ {
						lastHK = todayBJ
						_ = e.TriggerSync(ctx, "hk")
					}
				}

				// 3. 美股 SEC 13F（美东时间 America/New_York，周一至周五，自动处理夏令时/冬令时）：
				// SEC EDGAR 17:30 ET 截稿后于 18:15 ET 巡检 + 次日 08:30 ET 复核
				nowET := now.In(newYorkTZ)
				todayET := nowET.Format("2006-01-02")
				if isWeekday(nowET) {
					isUSPostClose := nowET.Hour() == 18 && nowET.Minute() >= 15
					isUSPreOpen := nowET.Hour() == 8 && nowET.Minute() >= 30
					if (isUSPostClose || isUSPreOpen) && lastUSSlot != fmtSlot(todayET, nowET.Hour()) {
						lastUSSlot = fmtSlot(todayET, nowET.Hour())
						_ = e.TriggerSync(ctx, "us")
					}
				}

				// 4. 加密资金（24/7）：每 5 分钟独立协程轻量刷新 OKX / Binance Vision / Hyperliquid / DeFiLlama
				cryptoTick++
				if cryptoTick%5 == 0 && e.Crypto != nil && e.cryptoBusy.CompareAndSwap(false, true) {
					e.wg.Add(1)
					go func() {
						defer e.wg.Done()
						defer e.cryptoBusy.Store(false)
						cctx, ccancel := context.WithTimeout(ctx, 2*time.Minute)
						defer ccancel()
						var err error
						defer func() { e.finishProgress("crypto_flow", err) }()
						err = e.Crypto.SyncAll(cctx)
						if err != nil {
							log.Printf("[capital:crypto] scheduled sync error: %v", err)
						}
					}()
				}
			}
		}
	}()
}

func (e *Engine) TriggerSyncAsync(market string) bool {
	queued := e.MarkSyncQueued(market)
	if len(queued) == 0 {
		return false
	}
	e.ctxMu.RLock()
	parent := e.baseCtx
	e.ctxMu.RUnlock()
	if parent == nil {
		parent = context.Background()
	}
	e.wg.Add(1)
	go func(markets []string) {
		defer e.wg.Done()
		_ = e.runMarkets(parent, markets)
	}(queued)
	return true
}

func (e *Engine) TriggerSync(ctx context.Context, market string) error {
	queued := e.MarkSyncQueued(market)
	if len(queued) == 0 {
		return nil
	}
	return e.runMarkets(ctx, queued)
}

func (e *Engine) runMarkets(ctx context.Context, markets []string) error {
	e.syncMu.Lock()
	defer e.syncMu.Unlock()

	sctx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()

	runOne := func(m string, fn func() error) (err error) {
		e.updateProgress(m, 0, 100, "正在连接官方数据源...")
		defer func() {
			e.finishProgress(m, err)
		}()
		err = fn()
		return err
	}

	var firstErr error
	for _, m := range markets {
		var err error
		switch m {
		case "cn_etf":
			log.Printf("[capital] syncing A-share National Team ETFs...")
			err = runOne("cn_etf", func() error { return e.CN.SyncAll(sctx, false) })
		case "us_13f":
			log.Printf("[capital] syncing US SEC 13F institutions...")
			err = runOne("us_13f", func() error { return e.US.SyncAll(sctx) })
		case "hk_flow":
			log.Printf("[capital] syncing HKEX Southbound & CCASS...")
			err = runOne("hk_flow", func() error { return e.HK.SyncAll(sctx) })
		case "crypto_flow":
			log.Printf("[capital] syncing Crypto capital flow (OKX / Binance Vision / Hyperliquid / DeFiLlama)...")
			err = runOne("crypto_flow", func() error {
				if e.Crypto == nil || !e.cryptoBusy.CompareAndSwap(false, true) {
					return nil
				}
				defer e.cryptoBusy.Store(false)
				return e.Crypto.SyncAll(sctx)
			})
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func isCNEODScheduleWindow(nowBJ time.Time, isCN bool) bool {
	wd := nowBJ.Weekday()
	morningMin := 45
	eveningMin := 30
	if !isCN {
		morningMin = 50
		eveningMin = 35
	}
	isMorning := (isWeekday(nowBJ) || wd == time.Saturday) && nowBJ.Hour() == 8 && nowBJ.Minute() >= morningMin
	isEvening := isWeekday(nowBJ) && (
		(nowBJ.Hour() == 19 && nowBJ.Minute() >= eveningMin) ||
		(nowBJ.Hour() == 21 && nowBJ.Minute() >= eveningMin) ||
		(!isCN && nowBJ.Hour() == 22 && nowBJ.Minute() >= eveningMin))
	return isMorning || isEvening
}

func fmtSlot(day string, hour int) string {
	return day + "-" + string(rune('0'+hour/10)) + string(rune('0'+hour%10))
}
