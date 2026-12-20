package quant

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/model"
)

var (
	reCNTicker     = regexp.MustCompile(`\b(60\d{4}|00\d{4}|30\d{4}|688\d{3})\.(SH|SZ)\b`)
	reHKTicker     = regexp.MustCompile(`\b(\d{4,5})\.HK\b`)
	reUSTicker     = regexp.MustCompile(`\b([A-Z]{2,5})\.US\b`)
	reCryptoTicker = regexp.MustCompile(`\b(BTC|ETH|SOL|BNB|XRP|DOGE|AVAX|LINK)/USDT\b`)
)

// BenchmarkSymbol returns the default index/benchmark ticker used for Forward alpha scoring.
func BenchmarkSymbol(mkt market.Market) string {
	switch mkt {
	case market.MarketCN:
		return "CN:510300.SH"
	case market.MarketHK:
		return "HK:02800.HK"
	case market.MarketUS:
		return "US:SPY.US"
	case market.MarketCrypto:
		return "CRYPTO:BTC/USDT"
	default:
		return "US:SPY.US"
	}
}

// ExtractPrimarySymbol parses the first explicit canonical ticker mentioned in an event.
func ExtractPrimarySymbol(ev *model.IntelEvent) (string, market.Market, bool) {
	if ev == nil {
		return "", "", false
	}
	text := strings.ToUpper(ev.RawTitle + " " + ev.ZhTitle + " " + ev.Summary)
	if m := reCryptoTicker.FindStringSubmatch(text); len(m) > 1 {
		sym := "CRYPTO:" + m[1] + "/USDT"
		return sym, market.MarketCrypto, true
	}
	if m := reCNTicker.FindStringSubmatch(text); len(m) > 2 {
		sym := "CN:" + m[1] + "." + m[2]
		return sym, market.MarketCN, true
	}
	if m := reHKTicker.FindStringSubmatch(text); len(m) > 1 {
		code := m[1]
		for len(code) < 5 {
			code = "0" + code
		}
		return "HK:" + code + ".HK", market.MarketHK, true
	}
	if m := reUSTicker.FindStringSubmatch(text); len(m) > 1 {
		return "US:" + m[1] + ".US", market.MarketUS, true
	}
	return "", "", false
}

// FreezeEventSignal persists high-score finance events into q_frozen_signals for forward alpha tracking.
func FreezeEventSignal(ctx context.Context, gw *Gateway, ev *model.IntelEvent) bool {
	if gw == nil || gw.ledger == nil || ev == nil {
		return false
	}
	if ev.Score < 8 || !strings.EqualFold(strings.TrimSpace(ev.Category), "finance") {
		return false
	}
	canon, mkt, ok := ExtractPrimarySymbol(ev)
	if !ok {
		return false
	}
	refPrice := 0.0
	if gw.bars != nil {
		if lb, exists := gw.bars.LatestBar(canon); exists && lb.Close > 0 {
			refPrice = lb.Close
		}
	}
	if refPrice <= 0 {
		return false
	}
	sigID := fmt.Sprintf("ev-%s", strings.TrimSpace(ev.EventCode))
	if sigID == "ev-" {
		sigID = fmt.Sprintf("ev-%d-%s", ev.ID, canon)
	}
	conf := ev.Score * 10
	if conf > 95 {
		conf = 95
	}
	if conf < 0 {
		conf = 0
	}
	bullCase := strings.TrimSpace(ev.ZhTitle)
	if bullCase == "" {
		bullCase = strings.TrimSpace(ev.RawTitle)
	}
	_, created, err := gw.ledger.SaveFrozenSignal(ctx, ledger.FrozenSignal{
		SignalID:         sigID,
		EventCode:        ev.EventCode,
		Symbol:           canon,
		Market:           mkt,
		SourceName:       ev.SourceName,
		BullCase:         bullCase,
		InvalidationRule: fmt.Sprintf("跌破基准价 %.2f (-4%%)", refPrice*0.96),
		Confidence:       conf,
		RefPrice:         refPrice,
		CreatedAt:        ev.PublishedAt,
	})
	if err != nil {
		log.Printf("[quant-sched] freeze signal failed for %s: %v", canon, err)
		return false
	}
	return created
}

// DailyCloseLoader returns the closest daily bar close at or after targetDate (and a baseline close).
type DailyCloseLoader func(ctx context.Context, sym string) []market.Bar

// RunForwardSettlementPass evaluates frozen signals that have matured to 1d / 5d / 20d.
func RunForwardSettlementPass(ctx context.Context, gw *Gateway, loadDaily DailyCloseLoader, now time.Time) int {
	if gw == nil || gw.ledger == nil || loadDaily == nil {
		return 0
	}
	sigs, err := gw.ledger.ListFrozenSignals(ctx, "", 200)
	if err != nil || len(sigs) == 0 {
		return 0
	}
	horizons := []int{1, 5, 20}
	benchCache := make(map[string][]market.Bar)
	symCache := make(map[string][]market.Bar)
	settled := 0

	getBars := func(sym string, cache map[string][]market.Bar) []market.Bar {
		if b, ok := cache[sym]; ok {
			return b
		}
		b := loadDaily(ctx, sym)
		cache[sym] = b
		return b
	}

	for _, sig := range sigs {
		if sig.RefPrice <= 0 || sig.CreatedAt <= 0 {
			continue
		}
		ageDays := int(now.Sub(time.Unix(sig.CreatedAt, 0)).Hours() / 24)
		if ageDays < 1 {
			continue
		}
		symBars := getBars(sig.Symbol, symCache)
		benchBars := getBars(BenchmarkSymbol(sig.Market), benchCache)
		if len(symBars) == 0 || len(benchBars) == 0 {
			continue
		}
		for _, h := range horizons {
			if ageDays < h {
				continue
			}
			targetTS := sig.CreatedAt + int64(h)*86400
			sEnd, ok1 := closeAtOrAfter(symBars, targetTS)
			bStart, ok2 := closeAtOrAfter(benchBars, sig.CreatedAt)
			bEnd, ok3 := closeAtOrAfter(benchBars, targetTS)
			if !ok1 || !ok2 || !ok3 || bStart <= 0 {
				continue
			}
			sRet := (sEnd - sig.RefPrice) / sig.RefPrice * 100.0
			bRet := (bEnd - bStart) / bStart * 100.0
			if _, err := gw.ledger.RecordForwardOutcome(ctx, sig.SignalID, h, sRet, bRet); err == nil {
				settled++
			}
		}
	}
	return settled
}

func closeAtOrAfter(bars []market.Bar, targetUnix int64) (float64, bool) {
	for _, b := range bars {
		ts := b.CloseTimeMS / 1000
		if ts >= targetUnix && b.Close > 0 {
			return b.Close, true
		}
	}
	return 0, false
}

// RunEODPass computes deterministic zero-token daily settlement reports for accounts whose market closed.
func RunEODPass(ctx context.Context, gw *Gateway, now time.Time, forceAll bool, onPostmortem func(ledger.EODReport)) int {
	if gw == nil || gw.ledger == nil {
		return 0
	}
	accs, err := gw.ledger.ListAccounts(ctx)
	if err != nil {
		return 0
	}
	done := 0
	for _, acc := range accs {
		mkt := accountMarket(acc.AccountID)
		if !forceAll && !isEODWindow(mkt, now) {
			continue
		}
		loc := market.Location(mkt)
		dayKey := now.In(loc).Format("2006-01-02")
		prevReports, _ := gw.ledger.ListEODReports(ctx, acc.AccountID, 30)
		prevEq := acc.Equity
		peakEq := acc.Equity
		for _, pr := range prevReports {
			if pr.ReportDate < dayKey && prevEq == acc.Equity && pr.Equity > 0 {
				prevEq = pr.Equity
			}
			if pr.Equity > peakEq {
				peakEq = pr.Equity
			}
		}
		rep, err := gw.ledger.ComputeEODSettlement(ctx, ledger.EODInput{
			ReportDate: dayKey,
			AccountID:  acc.AccountID,
			PrevEquity: prevEq,
			PeakEquity: peakEq,
		})
		if err != nil {
			continue
		}
		done++
		if rep.NeedsLLMPostmortem && onPostmortem != nil {
			onPostmortem(rep)
		}
	}
	return done
}

func accountMarket(accountID string) market.Market {
	id := strings.ToLower(accountID)
	switch {
	case strings.HasPrefix(id, "cn_"):
		return market.MarketCN
	case strings.HasPrefix(id, "hk_"):
		return market.MarketHK
	case strings.HasPrefix(id, "us_"):
		return market.MarketUS
	default:
		return market.MarketCrypto
	}
}

func isEODWindow(mkt market.Market, now time.Time) bool {
	local := now.In(market.Location(mkt))
	if mkt != market.MarketCrypto && (local.Weekday() == time.Saturday || local.Weekday() == time.Sunday) {
		return false
	}
	hhmm := local.Hour()*100 + local.Minute()
	switch mkt {
	case market.MarketCN:
		return hhmm >= 1510 && hhmm < 1530
	case market.MarketHK:
		return hhmm >= 1610 && hhmm < 1630
	case market.MarketUS:
		return hhmm >= 1615 && hhmm < 1635
	case market.MarketCrypto:
		return hhmm >= 5 && hhmm < 25
	default:
		return false
	}
}

// RunDynamicRiskPass updates MarketRegime caps for all four markets from benchmark bars.
func RunDynamicRiskPass(ctx context.Context, gw *Gateway, loadDaily DailyCloseLoader) {
	if gw == nil {
		return
	}
	mkts := []market.Market{market.MarketCN, market.MarketHK, market.MarketUS, market.MarketCrypto}
	for _, mkt := range mkts {
		bench := BenchmarkSymbol(mkt)
		var bars []market.Bar
		if gw.bars != nil {
			if syn, err := gw.bars.Synthesize(bench, "30m"); err == nil && len(syn) >= 14 {
				bars = syn
			}
		}
		if len(bars) < 14 && loadDaily != nil {
			bars = loadDaily(ctx, bench)
		}
		if len(bars) < 5 {
			continue
		}
		adx := market.ComputeADX(bars, 14)
		atr := market.ComputeATR(bars, 14)
		lastClose := bars[len(bars)-1].Close
		volPct := 0.0
		if lastClose > 0 {
			volPct = (atr / lastClose) * 100.0
		}
		gw.SetMarketRegime(mkt, EvaluateMarketRegime(mkt, adx, volPct))
	}
}

// StartClosedLoopSchedulers runs hourly Forward settlement, EOD settlement checks, and 15m dynamic regime updates.
func StartClosedLoopSchedulers(
	ctx context.Context,
	gw *Gateway,
	loadDaily DailyCloseLoader,
	onPostmortem func(ledger.EODReport),
) {
	if gw == nil {
		return
	}
	var mu sync.Mutex
	lastEODKey := make(map[string]string)

	go func() {
		// Initial regime refresh shortly after boot once BarFeeder starts warming.
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
			RunDynamicRiskPass(ctx, gw, loadDaily)
		}

		regimeTick := time.NewTicker(15 * time.Minute)
		forwardTick := time.NewTicker(1 * time.Hour)
		eodTick := time.NewTicker(5 * time.Minute)
		defer regimeTick.Stop()
		defer forwardTick.Stop()
		defer eodTick.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-regimeTick.C:
				RunDynamicRiskPass(ctx, gw, loadDaily)
			case <-forwardTick.C:
				n := RunForwardSettlementPass(ctx, gw, loadDaily, time.Now())
				if n > 0 {
					log.Printf("[quant-sched] forward settlement updated %d outcome(s)", n)
				}
			case now := <-eodTick.C:
				mu.Lock()
				for _, mkt := range []market.Market{market.MarketCN, market.MarketHK, market.MarketUS, market.MarketCrypto} {
					if !isEODWindow(mkt, now) {
						continue
					}
					dayKey := string(mkt) + ":" + now.In(market.Location(mkt)).Format("2006-01-02")
					if lastEODKey[string(mkt)] == dayKey {
						continue
					}
					lastEODKey[string(mkt)] = dayKey
					RunEODPass(ctx, gw, now, false, onPostmortem)
				}
				mu.Unlock()
			}
		}
	}()
}
