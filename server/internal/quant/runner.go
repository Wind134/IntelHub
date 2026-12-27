package quant

import (
	"context"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/diag"
	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
)

const DefaultRunnerInterval = 60 * time.Second

// MarketScanStat records the latest background evaluation summary for one market.
type MarketScanStat struct {
	Market           string `json:"market"`
	LastScanAt       int64  `json:"last_scan_at"`
	SymbolsScanned   int    `json:"symbols_scanned"`
	ActiveStrategies int    `json:"active_strategies"`
	HitsGenerated    int    `json:"hits_generated"`
	ExitsGenerated   int    `json:"exits_generated"`
	LastNote         string `json:"last_note,omitempty"`
}

// RunnerStatus exposes live StrategyRunner telemetry to the client UI.
type RunnerStatus struct {
	Running     bool                      `json:"running"`
	IntervalSec int64                     `json:"interval_sec"`
	LastScanAt  int64                     `json:"last_scan_at"`
	TotalScans  int64                     `json:"total_scans"`
	ByMarket    map[string]MarketScanStat `json:"by_market"`
}

// StrategyContext bundles multi-timeframe technicals with optional funding, flow, and catalyst factors.
type StrategyContext struct {
	Report               market.ResonanceReport
	Bars5m               []market.Bar
	Bars30m              []market.Bar
	HasCryptoFunding     bool
	CryptoFundingAnnual  float64
	CryptoTakerNetUSD    float64
	HasCapitalFlow       bool
	CapitalFlowNet       float64
	HasFirsthandCatalyst bool
	CryptoWeather        *CryptoWeatherItem
	ETFRotation          *ETFRotationSnapshot
	FngAvailable         bool
	FngValue             int
	FngChange5D          int
}

// FactorProvider supplies external capital-flow, crypto funding, and firsthand event factors for a symbol.
type FactorProvider func(ctx context.Context, symbol string, mkt market.Market, sctx *StrategyContext)

// StrategyRunner periodically evaluates enabled concurrent strategies across all four markets,
// auto-executes paper / emergency stop-loss intents per RiskPolicy, and monitors open exits.
type StrategyRunner struct {
	gw       *Gateway
	interval time.Duration
	onIntent func(ledger.OrderIntent)

	mu                sync.RWMutex
	running           bool
	lastScanAt        int64
	totalScans        int64
	byMarket          map[market.Market]MarketScanStat
	highWater         map[string]float64
	lastProposedBarMS map[string]int64
	extraSymbolsFn    ExtraSymbolsProvider
	factorProviderFn  FactorProvider
	dailyBarsFn       func(ctx context.Context, sym string) []market.Bar
}

// SetFactorProvider attaches optional funding/flow/event factor enrichment for StrategyRunner.
func (r *StrategyRunner) SetFactorProvider(fn FactorProvider) {
	r.mu.Lock()
	r.factorProviderFn = fn
	r.mu.Unlock()
}

// SetDailyBarsProvider attaches an optional external historical 1d bar loader for accurate resonance scoring.
func (r *StrategyRunner) SetDailyBarsProvider(fn func(ctx context.Context, sym string) []market.Bar) {
	r.mu.Lock()
	r.dailyBarsFn = fn
	r.mu.Unlock()
}

// SetExtraSymbolsProvider attaches a callback supplying user watchlist symbols to scan alongside presets.
func (r *StrategyRunner) SetExtraSymbolsProvider(fn ExtraSymbolsProvider) {
	r.mu.Lock()
	r.extraSymbolsFn = fn
	r.mu.Unlock()
}

func (r *StrategyRunner) activeSymbols(ctx context.Context) []string {
	r.mu.RLock()
	fn := r.extraSymbolsFn
	r.mu.RUnlock()
	var extra []string
	if fn != nil {
		extra = fn(ctx)
	}
	return MergeSymbolUniverse(extra)
}

func NewStrategyRunner(gw *Gateway, interval time.Duration, onIntent func(ledger.OrderIntent)) *StrategyRunner {
	if interval <= 0 {
		interval = DefaultRunnerInterval
	}
	return &StrategyRunner{
		gw:                gw,
		interval:          interval,
		onIntent:          onIntent,
		byMarket:          make(map[market.Market]MarketScanStat),
		highWater:         make(map[string]float64),
		lastProposedBarMS: make(map[string]int64),
	}
}

func computeRSI(closes []float64, period int) float64 {
	if len(closes) < period+1 || period <= 0 {
		return 50
	}
	var gain, loss float64
	start := len(closes) - period
	for i := start; i < len(closes); i++ {
		d := closes[i] - closes[i-1]
		if d > 0 {
			gain += d
		} else {
			loss -= d
		}
	}
	if loss == 0 {
		if gain == 0 {
			return 50
		}
		return 100
	}
	rs := (gain / float64(period)) / (loss / float64(period))
	return 100.0 - (100.0 / (1.0 + rs))
}

func bollingerLowerBand(bars []market.Bar, period int) (lower float64, ok bool) {
	if len(bars) < period || period < 5 {
		return 0, false
	}
	slice := bars[len(bars)-period:]
	var sum float64
	for _, b := range slice {
		sum += b.Close
	}
	mean := sum / float64(period)
	var sq float64
	for _, b := range slice {
		d := b.Close - mean
		sq += d * d
	}
	std := math.Sqrt(sq / float64(period))
	return mean - 2.0*std, true
}

func evalStrategySignal(strategyID string, sc StrategyContext) (hit bool, reason string, waitNote string) {
	rep := sc.Report
	if rep.LatestClose <= 0 || rep.SuggestedStopLoss <= 0 || rep.SuggestedStopLoss >= rep.LatestClose {
		return false, "", ""
	}
	closes5 := make([]float64, len(sc.Bars5m))
	for i, b := range sc.Bars5m {
		closes5[i] = b.Close
	}
	rsi5 := computeRSI(closes5, 14)
	nearEMA21 := rep.EMA21_5m > 0 && rep.LatestClose >= rep.EMA21_5m*0.985 && rep.LatestClose <= rep.EMA21_5m*1.008

	switch strategyID {
	case "MultiTFResonanceBreakout", "CryptoElasticTrendV2", "USVolSqueezeBreakout":
		if !rep.SampleSufficient {
			return false, "", "等待样本预热"
		}
		if rep.Aligned && rep.MicroSetupReady && rep.ADX >= 20 {
			return true, fmt.Sprintf("%s 多周期放量突破 %d/100 (ADX %.1f)", strategyID, rep.Score, rep.ADX), ""
		}
	case "HKUSAdxMomentumSwing", "CNETFMomentumRotation":
		if !rep.SampleSufficient {
			return false, "", "等待样本预热"
		}
		if rep.Aligned && rep.Score >= 70 && rep.ADX >= 22 {
			return true, fmt.Sprintf("%s 趋势动量 %d/100 (ADX %.1f)", strategyID, rep.Score, rep.ADX), ""
		}
	case "AICatalystPullbackAlpha", "USMeanReversionOversold", "CNLimitPullbackRebound":
		if rep.MacroTrendUp && nearEMA21 && (rsi5 <= 42 || rep.MicroSetupReady) {
			return true, fmt.Sprintf("%s 回踩EMA21企稳 (RSI %.1f)", strategyID, rsi5), ""
		}
	case "CryptoFundingSqueezeWatch":
		if !sc.HasCryptoFunding {
			return false, "", "等待资金费率因子"
		}
		if sc.CryptoFundingAnnual <= -5.0 && sc.CryptoTakerNetUSD > 0 && rsi5 <= 45 {
			return true, fmt.Sprintf("%s 负费率轧空 (费率%.1f%% RSI%.1f)", strategyID, sc.CryptoFundingAnnual, rsi5), ""
		}
	case "CryptoGridRangeNeutral":
		bbLow, hasBB := bollingerLowerBand(sc.Bars5m, 30)
		if !hasBB {
			return false, "", "等待布林带样本(30根)"
		}
		if rep.ADX > 0 && rep.ADX < 18 && rep.LatestClose <= bbLow*1.006 {
			return true, fmt.Sprintf("%s 震荡下轨网格 (ADX %.1f)", strategyID, rep.ADX), ""
		}
	case "CryptoMarkovFngGuard":
		if sc.CryptoWeather == nil || sc.CryptoWeather.State == weatherCodeWarmingUp {
			return false, "", "等待4小时市场状态数据"
		}
		if !sc.CryptoWeather.BuyAllowed {
			return false, "", "市场状态或情绪防守中"
		}
		calmDip := sc.CryptoWeather.State == weatherCodeTrendUp ||
			(sc.FngAvailable && sc.FngValue <= 25 && sc.CryptoWeather.NextRiskProbPct < 25)
		if calmDip && (rep.MacroTrendUp || nearEMA21) && (rsi5 <= 45 || rep.MicroSetupReady) {
			return true, fmt.Sprintf("加密4小时状态护航低吸 (%s %.0f%%, RSI %.1f)", sc.CryptoWeather.StateLabel, sc.CryptoWeather.StateProbPct, rsi5), ""
		}
	case "CryptoMarkovFngSniper":
		if sc.CryptoWeather == nil || sc.CryptoWeather.State == weatherCodeWarmingUp {
			return false, "", "等待4小时市场状态数据"
		}
		if !sc.CryptoWeather.BuyAllowed || sc.CryptoWeather.State != weatherCodeTrendUp || sc.CryptoWeather.NextRiskProbPct >= 22 {
			return false, "", "严选等待低风险趋势窗口"
		}
		if sc.FngAvailable && sc.FngValue > 68 {
			return false, "", "情绪偏高暂不狙击"
		}
		if nearEMA21 && rsi5 <= 38 && rep.Score >= 65 {
			return true, fmt.Sprintf("加密情绪严选狙击低吸 (%s %.0f%%, RSI %.1f)", sc.CryptoWeather.StateLabel, sc.CryptoWeather.StateProbPct, rsi5), ""
		}
	case "ETFRiskParityTrend", "ETFDualMomTop2":
		if sc.ETFRotation == nil || len(sc.ETFRotation.Strategies) == 0 {
			return false, "", "等待跨资产ETF配置数据"
		}
		targetPlanID := etfStrategyRiskParity
		label := "稳健分散"
		if strategyID == "ETFDualMomTop2" {
			targetPlanID = etfStrategyDualMom
			label = "双动量精选"
		}
		var plan *ETFStrategyPlan
		for i := range sc.ETFRotation.Strategies {
			if sc.ETFRotation.Strategies[i].ID == targetPlanID {
				plan = &sc.ETFRotation.Strategies[i]
				break
			}
		}
		if plan == nil {
			return false, "", "等待跨资产ETF配置数据"
		}
		for _, a := range plan.Allocations {
			if strings.EqualFold(a.Symbol, rep.Symbol) && a.TargetWeightPct >= 10.0 {
				if rep.MacroTrendUp || a.IsBond || isETFBondSymbol(rep.Symbol) {
					return true, fmt.Sprintf("跨资产%s目标配置 %.1f%% (%s)", label, a.TargetWeightPct, a.Name), ""
				}
				return false, "", "等待趋势确认"
			}
		}
		return false, "", "当前不在目标配置名单中"
	case "CNFlowRotationTPlus1", "HKSouthboundCCASSFollow":
		if !sc.HasCapitalFlow {
			return false, "", "等待资金流因子"
		}
		if sc.CapitalFlowNet > 0 && rep.Score >= 60 && rep.MicroSetupReady {
			return true, fmt.Sprintf("%s 资金流共振 (+%.0f)", strategyID, sc.CapitalFlowNet), ""
		}
	case "USPostEarningsDriftPEAD", "HKEarningsGapFollow":
		if !sc.HasFirsthandCatalyst {
			return false, "", "等待一手事件催化"
		}
		if rep.Aligned && rep.Score >= 65 {
			return true, fmt.Sprintf("%s 一手催化共振 %d/100", strategyID, rep.Score), ""
		}
	default:
		if rep.Aligned && rep.SampleSufficient && rep.Score >= 70 {
			return true, fmt.Sprintf("%s 共振 %d/100", strategyID, rep.Score), ""
		}
	}
	return false, "", ""
}

func (r *StrategyRunner) shouldAutoExecute(ctx context.Context, acctID string, it ledger.OrderIntent) bool {
	if r == nil || r.gw == nil {
		return false
	}
	return r.gw.ShouldAutoExecute(ctx, acctID, it)
}

// strategyMatchesResonance keeps backward-compatible evaluation for tests without external factors.
func strategyMatchesResonance(strategyID string, rep market.ResonanceReport) (bool, string) {
	ok, reason, _ := evalStrategySignal(strategyID, StrategyContext{Report: rep})
	return ok, reason
}

// ScanOnce runs a single evaluation pass across CN/HK/US/CRYPTO markets.
func (r *StrategyRunner) ScanOnce(ctx context.Context) RunnerStatus {
	if r == nil || r.gw == nil || r.gw.ledger == nil || r.gw.bars == nil {
		return r.Status()
	}
	now := r.gw.now()
	nowUnix := now.Unix()
	// Expire stale PENDING intents first so expired stop-loss intents never deadlock positions.
	_, _ = r.gw.ledger.ExpireStaleIntents(ctx, nowUnix)
	activeByMkt := r.gw.ActiveStrategies(ctx)

	pending, _ := r.gw.ledger.ListOrderIntents(ctx, "PENDING", 200)
	pendingBuy := make(map[string]bool)
	pendingSell := make(map[string]bool)
	for _, p := range pending {
		key := p.AccountID + "|" + p.Symbol
		if p.Side == "BUY" {
			pendingBuy[key] = true
		} else if p.Side == "SELL" {
			pendingSell[key] = true
		}
	}

	positions, _ := r.gw.ledger.ListPositions(ctx, "")
	openPos := make(map[string]ledger.Position)
	posByAcct := make(map[string][]ledger.Position)
	for _, p := range positions {
		if p.Qty > 0 {
			openPos[p.AccountID+"|"+p.Symbol] = p
			posByAcct[p.AccountID] = append(posByAcct[p.AccountID], p)
		}
	}

	// Group preset and user watchlist symbols by market.
	presetsByMkt := make(map[market.Market][]string)
	for _, sym := range r.activeSymbols(ctx) {
		canon, mkt, _, err := market.NormalizeSymbol(sym)
		if err == nil {
			presetsByMkt[mkt] = append(presetsByMkt[mkt], canon)
		}
	}

	newStats := make(map[market.Market]MarketScanStat, 4)
	r.mu.RLock()
	factorFn := r.factorProviderFn
	dailyFn := r.dailyBarsFn
	r.mu.RUnlock()

	for _, mkt := range market.AllMarkets() {
		activeIDs := activeByMkt[mkt]
		acctID := r.gw.AccountForMarket(mkt)
		inSession := r.gw.cal == nil || r.gw.cal.IsTradingSession(mkt, now.UTC())
		stat := MarketScanStat{
			Market:           string(mkt),
			LastScanAt:       nowUnix,
			ActiveStrategies: len(activeIDs),
		}

		// Build unique symbol scan list (core presets + open positions across ALL accounts in this market).
		seen := make(map[string]bool)
		var syms []string
		for _, s := range presetsByMkt[mkt] {
			if !seen[s] {
				seen[s] = true
				syms = append(syms, s)
			}
		}
		var mktAccounts []string
		mktAcctSeen := make(map[string]bool)
		for aid, ps := range posByAcct {
			for _, p := range ps {
				if p.Market == mkt {
					if !seen[p.Symbol] {
						seen[p.Symbol] = true
						syms = append(syms, p.Symbol)
					}
					if !mktAcctSeen[aid] {
						mktAcctSeen[aid] = true
						mktAccounts = append(mktAccounts, aid)
					}
				}
			}
		}

		prices := make(map[string]float64, len(syms))
		var adxSum float64
		var adxCnt int
		var notes []string

		var waitNote string
		for _, sym := range syms {
			var ext1d []market.Bar
			if dailyFn != nil && inSession && len(activeIDs) > 0 {
				ext1d = dailyFn(ctx, sym)
			}
			rep, err := market.AnalyzeResonanceWithDaily(r.gw.bars, sym, ext1d)
			if err != nil || rep.LatestClose <= 0 {
				continue
			}
			stat.SymbolsScanned++
			prices[sym] = rep.LatestClose
			if rep.ADX > 0 {
				adxSum += rep.ADX
				adxCnt++
			}

			key := acctID + "|" + sym
			r.mu.Lock()
			if rep.LatestClose > r.highWater[key] {
				r.highWater[key] = rep.LatestClose
			}
			r.mu.Unlock()

			// Skip automated BUY proposals outside trading session, without active strategy,
			// while holding, or when a pending BUY already exists.
			if !inSession || len(activeIDs) == 0 || pendingBuy[key] {
				continue
			}
			if _, held := openPos[key]; held {
				continue
			}

			latestBar, hasBar := r.gw.bars.LatestBar(sym)
			if !hasBar || latestBar.CloseTimeMS <= 0 {
				continue
			}
			barKey := acctID + "|" + sym + "|BUY"
			r.mu.RLock()
			lastBarMS := r.lastProposedBarMS[barKey]
			r.mu.RUnlock()
			if lastBarMS >= latestBar.CloseTimeMS {
				continue
			}

			b5, _ := r.gw.bars.Synthesize(sym, "5m")
			b30, _ := r.gw.bars.Synthesize(sym, "30m")
			sctx := StrategyContext{Report: rep, Bars5m: b5, Bars30m: b30}
			if factorFn != nil {
				factorFn(ctx, sym, mkt, &sctx)
			}

			var hitReason string
			for _, sid := range activeIDs {
				if ok, reason, wn := evalStrategySignal(sid, sctx); ok {
					hitReason = reason
					break
				} else if wn != "" && waitNote == "" {
					waitNote = wn
				}
			}
			if hitReason == "" {
				continue
			}
			it, perr := r.gw.ProposeIntent(ctx, ProposeRequest{
				AccountID:       acctID,
				Symbol:          sym,
				Side:            "BUY",
				RefPrice:        rep.LatestClose,
				StopLoss:        rep.SuggestedStopLoss,
				ATR:             rep.ATR,
				Rationale:       "[策略引擎] " + hitReason,
				AllowOfflineSim: false,
			})
			if perr != nil {
				notes = append(notes, fmt.Sprintf("%s 跳过(%v)", sym, perr))
				continue
			}
			r.mu.Lock()
			r.lastProposedBarMS[barKey] = latestBar.CloseTimeMS
			r.mu.Unlock()
			if r.shouldAutoExecute(ctx, acctID, it) {
				filled, aerr := r.gw.ApproveIntent(ctx, it.IntentID, 0, "strategy-runner-auto")
				if aerr != nil {
					if curIt, gerr := r.gw.ledger.GetOrderIntent(ctx, it.IntentID); gerr == nil && curIt != nil && curIt.Status == "PENDING" {
						_, _ = r.gw.RejectIntent(ctx, it.IntentID, fmt.Sprintf("auto-exec blocked: %v", aerr), "strategy-runner-auto")
					}
					diag.Record(diag.Entry{
						Level:     diag.LevelWarn,
						Source:    diag.SourceServer,
						Module:    "runner",
						Code:      "AUTO_EXEC_BLOCKED",
						Symbol:    sym,
						AccountID: acctID,
						Detail:    fmt.Sprintf("buy auto-exec blocked: %v", aerr),
					})
					notes = append(notes, fmt.Sprintf("%s 自动执行拦截(%v)", sym, aerr))
				} else {
					stat.HitsGenerated++
					notes = append(notes, fmt.Sprintf("自动买入 %s", sym))
					if r.onIntent != nil {
						r.onIntent(filled)
					}
				}
				continue
			}
			pendingBuy[key] = true
			stat.HitsGenerated++
			notes = append(notes, fmt.Sprintf("拟买 %s", sym))
			if r.onIntent != nil {
				r.onIntent(it)
			}
		}

		// Evaluate exit rules across ALL accounts holding positions in this market (never orphaned by QMT toggle).
		avgADX := 20.0
		if adxCnt > 0 {
			avgADX = adxSum / float64(adxCnt)
		}
		for _, exitAcctID := range mktAccounts {
			acctPositions := posByAcct[exitAcctID]
			if len(acctPositions) == 0 {
				continue
			}
			r.mu.RLock()
			hwSnap := make(map[string]float64, len(acctPositions))
			for _, p := range acctPositions {
				if p.Market == mkt {
					hwSnap[p.Symbol] = r.highWater[exitAcctID+"|"+p.Symbol]
				}
			}
			r.mu.RUnlock()

			decisions, err := r.gw.EvaluateExits(ctx, exitAcctID, prices, hwSnap, avgADX)
			if err != nil {
				continue
			}
			for _, dec := range decisions {
				if !dec.ShouldExit {
					continue
				}
				key := exitAcctID + "|" + dec.Symbol
				pos, ok := openPos[key]
				if !ok || pos.Market != mkt || pendingSell[key] {
					continue
				}
				isEmergency := dec.Reason == "STOP_LOSS"
				if !inSession && !isEmergency {
					continue
				}
				latestBar, hasBar := r.gw.bars.LatestBar(dec.Symbol)
				sellBarKey := exitAcctID + "|" + dec.Symbol + "|SELL"
				if hasBar && latestBar.CloseTimeMS > 0 {
					r.mu.RLock()
					lastSellMS := r.lastProposedBarMS[sellBarKey]
					r.mu.RUnlock()
					if lastSellMS >= latestBar.CloseTimeMS {
						continue
					}
				}
				px := prices[dec.Symbol]
				if px <= 0 {
					continue
				}
				it, perr := r.gw.ProposeIntent(ctx, ProposeRequest{
					AccountID:       exitAcctID,
					Symbol:          dec.Symbol,
					Side:            "SELL",
					Qty:             pos.Qty,
					RefPrice:        px,
					Rationale:       fmt.Sprintf("[策略退场] %s: %s", dec.Reason, dec.Detail),
					IsEmergencyExit: isEmergency,
					AllowOfflineSim: false,
				})
				if perr != nil {
					continue
				}
				if r.shouldAutoExecute(ctx, exitAcctID, it) {
					filled, aerr := r.gw.ApproveIntent(ctx, it.IntentID, 0, "strategy-runner-auto")
					if aerr != nil {
						// Do not advance lastProposedBarMS on failed emergency exit so next scan retries immediately.
						if curIt, gerr := r.gw.ledger.GetOrderIntent(ctx, it.IntentID); gerr == nil && curIt != nil && curIt.Status == "PENDING" {
							_, _ = r.gw.RejectIntent(ctx, it.IntentID, fmt.Sprintf("auto-exec retry: %v", aerr), "strategy-runner-auto")
						}
						diag.Record(diag.Entry{
							Level:     diag.LevelWarn,
							Source:    diag.SourceServer,
							Module:    "runner",
							Code:      "AUTO_EXEC_BLOCKED",
							Symbol:    dec.Symbol,
							AccountID: exitAcctID,
							Detail:    fmt.Sprintf("exit auto-exec blocked: %v", aerr),
						})
						notes = append(notes, fmt.Sprintf("%s 自动退场拦截(%v)", dec.Symbol, aerr))
					} else {
						if hasBar && latestBar.CloseTimeMS > 0 {
							r.mu.Lock()
							r.lastProposedBarMS[sellBarKey] = latestBar.CloseTimeMS
							r.mu.Unlock()
						}
						stat.ExitsGenerated++
						notes = append(notes, fmt.Sprintf("自动退场 %s(%s)", dec.Symbol, dec.Reason))
						if r.onIntent != nil {
							r.onIntent(filled)
						}
					}
					continue
				}
				if hasBar && latestBar.CloseTimeMS > 0 {
					r.mu.Lock()
					r.lastProposedBarMS[sellBarKey] = latestBar.CloseTimeMS
					r.mu.Unlock()
				}
				pendingSell[key] = true
				stat.ExitsGenerated++
				notes = append(notes, fmt.Sprintf("拟卖 %s(%s)", dec.Symbol, dec.Reason))
				if r.onIntent != nil {
					r.onIntent(it)
				}
			}
		}

		if len(notes) > 0 {
			if len(notes) > 2 {
				notes = notes[:2]
			}
			stat.LastNote = strings.Join(notes, " · ")
		} else if len(activeIDs) == 0 {
			stat.LastNote = "未启用策略"
		} else if !inSession {
			stat.LastNote = "休市中，暂停自动开仓扫描"
		} else if stat.SymbolsScanned == 0 {
			stat.LastNote = "等待 K 线样本预热"
		} else if waitNote != "" {
			stat.LastNote = waitNote
		} else {
			stat.LastNote = "扫描完成，暂无满足条件信号"
		}
		newStats[mkt] = stat
	}

	r.mu.Lock()
	r.lastScanAt = nowUnix
	r.totalScans++
	r.byMarket = newStats
	r.mu.Unlock()
	return r.Status()
}

// Status returns a thread-safe snapshot of StrategyRunner telemetry.
func (r *StrategyRunner) Status() RunnerStatus {
	if r == nil {
		return RunnerStatus{ByMarket: map[string]MarketScanStat{}}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	bm := make(map[string]MarketScanStat, len(r.byMarket))
	for k, v := range r.byMarket {
		bm[string(k)] = v
	}
	return RunnerStatus{
		Running:     r.running,
		IntervalSec: int64(r.interval.Seconds()),
		LastScanAt:  r.lastScanAt,
		TotalScans:  r.totalScans,
		ByMarket:    bm,
	}
}

// Start runs the background periodic strategy evaluation loop until ctx is cancelled.
func (r *StrategyRunner) Start(ctx context.Context) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return
	}
	r.running = true
	r.mu.Unlock()

	go func() {
		defer func() {
			r.mu.Lock()
			r.running = false
			r.mu.Unlock()
		}()
		ticker := time.NewTicker(r.interval)
		defer ticker.Stop()
		// Wait briefly for BarFeeder initial warmup before the first automatic scan.
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
			st := r.ScanOnce(ctx)
			log.Printf("[strategy-runner] initial scan #%d complete", st.TotalScans)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
				r.ScanOnce(sctx)
				cancel()
			}
		}
	}()
}
