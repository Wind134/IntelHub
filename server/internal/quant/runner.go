package quant

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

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

// StrategyRunner periodically evaluates enabled concurrent strategies across all four markets,
// generates deduplicated PENDING OrderIntents, and monitors open positions for exit triggers.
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

func accountForMarket(mkt market.Market) string {
	switch mkt {
	case market.MarketCN:
		return "cn_shadow"
	case market.MarketHK, market.MarketUS:
		return "futu_sim"
	case market.MarketCrypto:
		return "okx_paper"
	default:
		return "futu_sim"
	}
}

func strategyMatchesResonance(strategyID string, rep market.ResonanceReport) (bool, string) {
	if rep.LatestClose <= 0 || rep.SuggestedStopLoss <= 0 || rep.SuggestedStopLoss >= rep.LatestClose {
		return false, ""
	}
	switch strategyID {
	case "MultiTFResonanceBreakout", "CNFlowRotationTPlus1", "USPostEarningsDriftPEAD",
		"CryptoElasticTrendV2", "HKSouthboundCCASSFollow", "USOpeningRangeGapGo", "CryptoFirsthandLeadLag":
		if rep.Aligned && rep.Score >= 65 {
			return true, fmt.Sprintf("%s 共振 %d/100 (ADX %.1f)", strategyID, rep.Score, rep.ADX)
		}
	case "HKUSAdxMomentumSwing":
		if rep.Aligned && rep.Score >= 65 && rep.ADX >= 18 {
			return true, fmt.Sprintf("%s 趋势动量 %d/100 (ADX %.1f)", strategyID, rep.Score, rep.ADX)
		}
	case "CatalystPullbackEMA21", "CNLimitUpFirstPullback", "HKLiquiditySweepReclaim",
		"USSpyMeanReversionDip", "CryptoFundingSqueezeReversal":
		if rep.Score >= 55 {
			return true, fmt.Sprintf("%s 回调低吸评分 %d/100", strategyID, rep.Score)
		}
	case "CryptoRangeGridADXLow":
		if rep.ADX > 0 && rep.ADX < 20 && rep.Score >= 45 {
			return true, fmt.Sprintf("%s 震荡低波动 %d/100 (ADX %.1f)", strategyID, rep.Score, rep.ADX)
		}
	default:
		if rep.Aligned && rep.Score >= 70 {
			return true, fmt.Sprintf("%s 共振 %d/100", strategyID, rep.Score)
		}
	}
	return false, ""
}

// ScanOnce runs a single evaluation pass across CN/HK/US/CRYPTO markets.
func (r *StrategyRunner) ScanOnce(ctx context.Context) RunnerStatus {
	if r == nil || r.gw == nil || r.gw.ledger == nil || r.gw.bars == nil {
		return r.Status()
	}
	now := r.gw.now()
	nowUnix := now.Unix()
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
	for _, mkt := range market.AllMarkets() {
		activeIDs := activeByMkt[mkt]
		acctID := accountForMarket(mkt)
		inSession := r.gw.cal == nil || r.gw.cal.IsTradingSession(mkt, now.UTC())
		stat := MarketScanStat{
			Market:           string(mkt),
			LastScanAt:       nowUnix,
			ActiveStrategies: len(activeIDs),
		}

		// Build unique symbol scan list (core presets + open positions in this market).
		seen := make(map[string]bool)
		var syms []string
		for _, s := range presetsByMkt[mkt] {
			if !seen[s] {
				seen[s] = true
				syms = append(syms, s)
			}
		}
		for _, p := range posByAcct[acctID] {
			if p.Market == mkt && !seen[p.Symbol] {
				seen[p.Symbol] = true
				syms = append(syms, p.Symbol)
			}
		}

		prices := make(map[string]float64, len(syms))
		var adxSum float64
		var adxCnt int
		var notes []string

		for _, sym := range syms {
			rep, err := market.AnalyzeResonance(r.gw.bars, sym)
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

			var hitReason string
			for _, sid := range activeIDs {
				if ok, reason := strategyMatchesResonance(sid, rep); ok {
					hitReason = reason
					break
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
			pendingBuy[key] = true
			stat.HitsGenerated++
			notes = append(notes, fmt.Sprintf("拟买 %s", sym))
			if r.onIntent != nil {
				r.onIntent(it)
			}
		}

		// Evaluate exit rules on open positions belonging to this market.
		if len(posByAcct[acctID]) > 0 {
			avgADX := 20.0
			if adxCnt > 0 {
				avgADX = adxSum / float64(adxCnt)
			}
			r.mu.RLock()
			hwSnap := make(map[string]float64, len(posByAcct[acctID]))
			for _, p := range posByAcct[acctID] {
				if p.Market == mkt {
					hwSnap[p.Symbol] = r.highWater[acctID+"|"+p.Symbol]
				}
			}
			r.mu.RUnlock()

			decisions, err := r.gw.EvaluateExits(ctx, acctID, prices, hwSnap, avgADX)
			if err == nil {
				for _, dec := range decisions {
					if !dec.ShouldExit {
						continue
					}
					key := acctID + "|" + dec.Symbol
					pos, ok := openPos[key]
					if !ok || pos.Market != mkt || pendingSell[key] {
						continue
					}
					isEmergency := dec.Reason == "STOP_LOSS"
					if !inSession && !isEmergency {
						continue
					}
					latestBar, hasBar := r.gw.bars.LatestBar(dec.Symbol)
					sellBarKey := acctID + "|" + dec.Symbol + "|SELL"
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
						AccountID:       acctID,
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
