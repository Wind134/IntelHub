package quant

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/diag"
	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/model"
)

var (
	reCNTicker        = regexp.MustCompile(`\b(60\d{4}|00\d{4}|30\d{4}|688\d{3}|51\d{4}|15\d{4})\.(SH|SZ)\b`)
	reHKTicker        = regexp.MustCompile(`\b(\d{4,5})\.HK\b`)
	reUSTicker        = regexp.MustCompile(`\b([A-Z]{1,5})\.US\b`)
	reCryptoTicker    = regexp.MustCompile(`\b(BTC|ETH|SOL|BNB|XRP|DOGE|AVAX|LINK)/USDT\b`)
	reUSDollarBare    = regexp.MustCompile(`\$([A-Z]{2,5})\b`)
	reUSExchangeBare  = regexp.MustCompile(`(?:NASDAQ|NYSE|AMEX)\s*[:：]\s*([A-Z]{1,5})\b`)
	reUSParenBare     = regexp.MustCompile(`[(\[（]\s*([A-Z]{2,5})\s*[)\]）]`)
	reCNBare          = regexp.MustCompile(`(?:^|[^0-9A-Z])((?:60|00|30|51|15)\d{4}|688\d{3})(?:$|[^0-9A-Z])`)
	reHKBareZero      = regexp.MustCompile(`(?:^|[^0-9A-Z])(0\d{4})(?:$|[^0-9A-Z])`)
	reHKParen         = regexp.MustCompile(`[(\[（]\s*(\d{4,5})\s*[)\]）]`)
	bareTickerStopSet = map[string]bool{
		"FED": true, "GDP": true, "CPI": true, "PPI": true, "IPO": true,
		"CEO": true, "CFO": true, "CTO": true, "SEC": true, "ETF": true,
		"USD": true, "RMB": true, "CNY": true, "HKD": true, "EUR": true,
		"JPY": true, "USA": true, "FOMC": true, "OPEC": true, "EPS": true,
		"YOY": true, "QOQ": true, "NAV": true, "AUM": true, "OTC": true,
		"API": true, "SDK": true, "ESG": true, "IMF": true, "WTO": true,
		"ECB": true, "BOJ": true, "PBOC": true, "GAAP": true, "EBIT": true,
		"PCE": true, "PMI": true, "NFP": true, "SPX": true, "VIX": true,
		"UTC": true, "GMT": true, "EST": true, "PST": true, "HKT": true,
	}
)

// KnownSymbolEntry maps human-readable Chinese/English names or aliases to a canonical ticker.
type KnownSymbolEntry struct {
	Canonical string
	Market    market.Market
	Code      string
	Aliases   []string
}

// PriceFallbackFunc returns a best-effort live/latest price when memory 1m bars are absent.
type PriceFallbackFunc func(ctx context.Context, canon string) float64

// DefaultKnownSymbols returns alias mappings for the built-in four-market core universe.
func DefaultKnownSymbols() []KnownSymbolEntry {
	return []KnownSymbolEntry{
		{Canonical: "CN:600519.SH", Market: market.MarketCN, Code: "600519.SH", Aliases: []string{"贵州茅台", "茅台"}},
		{Canonical: "CN:300750.SZ", Market: market.MarketCN, Code: "300750.SZ", Aliases: []string{"宁德时代"}},
		{Canonical: "CN:510300.SH", Market: market.MarketCN, Code: "510300.SH", Aliases: []string{"沪深300ETF", "沪深300"}},
		{Canonical: "HK:00700.HK", Market: market.MarketHK, Code: "00700.HK", Aliases: []string{"腾讯控股", "腾讯"}},
		{Canonical: "HK:09988.HK", Market: market.MarketHK, Code: "09988.HK", Aliases: []string{"阿里巴巴"}},
		{Canonical: "HK:03690.HK", Market: market.MarketHK, Code: "03690.HK", Aliases: []string{"美团"}},
		{Canonical: "US:AAPL.US", Market: market.MarketUS, Code: "AAPL.US", Aliases: []string{"APPLE", "苹果"}},
		{Canonical: "US:NVDA.US", Market: market.MarketUS, Code: "NVDA.US", Aliases: []string{"NVIDIA", "英伟达"}},
		{Canonical: "US:TSLA.US", Market: market.MarketUS, Code: "TSLA.US", Aliases: []string{"TESLA", "特斯拉"}},
		{Canonical: "US:MSFT.US", Market: market.MarketUS, Code: "MSFT.US", Aliases: []string{"MICROSOFT", "微软"}},
		{Canonical: "US:GOOGL.US", Market: market.MarketUS, Code: "GOOGL.US", Aliases: []string{"GOOGLE", "ALPHABET", "谷歌"}},
		{Canonical: "US:AMZN.US", Market: market.MarketUS, Code: "AMZN.US", Aliases: []string{"AMAZON", "亚马逊"}},
		{Canonical: "US:SPY.US", Market: market.MarketUS, Code: "SPY.US", Aliases: []string{"标普500ETF"}},
		{Canonical: "CRYPTO:BTC/USDT", Market: market.MarketCrypto, Code: "BTC/USDT", Aliases: []string{"BITCOIN", "比特币"}},
		{Canonical: "CRYPTO:ETH/USDT", Market: market.MarketCrypto, Code: "ETH/USDT", Aliases: []string{"ETHEREUM", "以太坊"}},
		{Canonical: "CRYPTO:SOL/USDT", Market: market.MarketCrypto, Code: "SOL/USDT", Aliases: []string{"SOLANA"}},
		{Canonical: "CRYPTO:BNB/USDT", Market: market.MarketCrypto, Code: "BNB/USDT", Aliases: []string{"BNB", "币安币"}},
		{Canonical: "CRYPTO:DOGE/USDT", Market: market.MarketCrypto, Code: "DOGE/USDT", Aliases: []string{"DOGECOIN", "狗狗币"}},
	}
}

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

// ExtractPrimarySymbol parses the first ticker mentioned in an event using default core aliases.
func ExtractPrimarySymbol(ev *model.IntelEvent) (string, market.Market, bool) {
	return ExtractPrimarySymbolWithKnown(ev, DefaultKnownSymbols())
}

// ExtractPrimarySymbolWithKnown parses explicit suffixed tickers, delimited bare tickers,
// bare A-share/HK numeric codes, and known Chinese/English aliases in priority order.
func ExtractPrimarySymbolWithKnown(ev *model.IntelEvent, known []KnownSymbolEntry) (string, market.Market, bool) {
	if ev == nil {
		return "", "", false
	}
	rawText := ev.RawTitle + " " + ev.ZhTitle + " " + ev.Summary
	text := strings.ToUpper(rawText)

	// 1. Explicit suffixed tickers (highest precision).
	if m := reCryptoTicker.FindStringSubmatch(text); len(m) > 1 {
		return "CRYPTO:" + m[1] + "/USDT", market.MarketCrypto, true
	}
	if m := reCNTicker.FindStringSubmatch(text); len(m) > 2 {
		return "CN:" + m[1] + "." + m[2], market.MarketCN, true
	}
	if m := reHKTicker.FindStringSubmatch(text); len(m) > 1 {
		return "HK:" + padHKCode(m[1]) + ".HK", market.MarketHK, true
	}
	if m := reUSTicker.FindStringSubmatch(text); len(m) > 1 {
		return "US:" + m[1] + ".US", market.MarketUS, true
	}

	// 2. Context-delimited bare US tickers ($AAPL, (NVDA), NASDAQ:NVDA).
	for _, re := range []*regexp.Regexp{reUSDollarBare, reUSExchangeBare, reUSParenBare} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if len(m) < 2 {
				continue
			}
			cand := m[1]
			if len(cand) < 2 || bareTickerStopSet[cand] {
				continue
			}
			return "US:" + cand + ".US", market.MarketUS, true
		}
	}

	// 3. Bare numeric CN / HK codes.
	if m := reCNBare.FindStringSubmatch(text); len(m) > 1 {
		code := m[1]
		suffix := ".SZ"
		if strings.HasPrefix(code, "60") || strings.HasPrefix(code, "688") || strings.HasPrefix(code, "51") {
			suffix = ".SH"
		}
		return "CN:" + code + suffix, market.MarketCN, true
	}
	if m := reHKBareZero.FindStringSubmatch(text); len(m) > 1 {
		return "HK:" + padHKCode(m[1]) + ".HK", market.MarketHK, true
	}
	if m := reHKParen.FindStringSubmatch(text); len(m) > 1 {
		return "HK:" + padHKCode(m[1]) + ".HK", market.MarketHK, true
	}

	// 4. Known Chinese/English aliases (ASCII aliases match on word boundaries).
	for _, ent := range known {
		if ent.Canonical == "" {
			continue
		}
		for _, alias := range ent.Aliases {
			a := strings.TrimSpace(alias)
			if a == "" {
				continue
			}
			if isASCIIString(a) {
				au := strings.ToUpper(a)
				if len(au) < 2 || bareTickerStopSet[au] {
					continue
				}
				if matchASCIIWord(text, au) {
					return ent.Canonical, ent.Market, true
				}
			} else if strings.Contains(rawText, a) {
				return ent.Canonical, ent.Market, true
			}
		}
	}
	return "", "", false
}

func padHKCode(code string) string {
	for len(code) < 5 {
		code = "0" + code
	}
	return code
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 128 {
			return false
		}
	}
	return true
}

func matchASCIIWord(haystack, needle string) bool {
	idx := 0
	for {
		pos := strings.Index(haystack[idx:], needle)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(needle)
		leftOK := start == 0 || !isAlphaNum(haystack[start-1])
		rightOK := end == len(haystack) || !isAlphaNum(haystack[end])
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isAlphaNum(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// FreezeEventSignal persists high-score finance events into q_frozen_signals using defaults.
func FreezeEventSignal(ctx context.Context, gw *Gateway, ev *model.IntelEvent) bool {
	return FreezeEventSignalWithOptions(ctx, gw, ev, DefaultKnownSymbols(), nil)
}

// FreezeEventSignalWithOptions persists high-score finance events using custom known aliases and price fallback.
func FreezeEventSignalWithOptions(
	ctx context.Context,
	gw *Gateway,
	ev *model.IntelEvent,
	known []KnownSymbolEntry,
	priceFallback PriceFallbackFunc,
) bool {
	if gw == nil || gw.ledger == nil || ev == nil {
		return false
	}
	if ev.Score < 8 || !strings.EqualFold(strings.TrimSpace(ev.Category), "finance") {
		return false
	}
	src := strings.ToLower(strings.TrimSpace(ev.SourceName))
	if src == "quant-reconciler" || src == "quant-eod" {
		return false
	}
	canon, mkt, ok := ExtractPrimarySymbolWithKnown(ev, known)
	if !ok {
		log.Printf("[quant-sched] skip signal freeze (no ticker in %s): %s", ev.SourceName, firstNonEmptyTitle(ev))
		return false
	}
	refPrice := 0.0
	createdAt := ev.PublishedAt
	if gw.bars != nil {
		if lb, exists := gw.bars.LatestBar(canon); exists && lb.Close > 0 {
			refPrice = lb.Close
			if lb.CloseTimeMS > 0 {
				createdAt = lb.CloseTimeMS / 1000
			}
		}
	}
	if refPrice <= 0 && priceFallback != nil {
		if fb := priceFallback(ctx, canon); fb > 0 {
			refPrice = fb
		}
	}
	if createdAt <= 0 {
		createdAt = time.Now().Unix()
	}
	if refPrice <= 0 {
		diag.Record(diag.Entry{
			Level:  diag.LevelWarn,
			Source: diag.SourceServer,
			Module: "sched",
			Code:   "FORWARD_SKIP",
			Symbol: canon,
			Detail: fmt.Sprintf("missing reference price for %s (%s)", canon, firstNonEmptyTitle(ev)),
		})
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
	bullCase := firstNonEmptyTitle(ev)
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
		CreatedAt:        createdAt,
	})
	if err != nil {
		log.Printf("[quant-sched] freeze signal failed for %s: %v", canon, err)
		diag.Record(diag.Entry{
			Level:  diag.LevelError,
			Source: diag.SourceServer,
			Module: "sched",
			Code:   "FORWARD_SKIP",
			Symbol: canon,
			Detail: fmt.Sprintf("save frozen signal failed: %v", err),
		})
		return false
	}
	return created
}

func firstNonEmptyTitle(ev *model.IntelEvent) string {
	if s := strings.TrimSpace(ev.ZhTitle); s != "" {
		return s
	}
	return strings.TrimSpace(ev.RawTitle)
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
			if done, herr := gw.ledger.HasForwardOutcome(ctx, sig.SignalID, h); herr == nil && done {
				continue
			}
			targetTS := sig.CreatedAt + int64(h)*86400
			sEnd, ok1 := closeAtOrAfter(symBars, targetTS, 7*86400)
			bStart, ok2 := closeAtOrAfter(benchBars, sig.CreatedAt, 7*86400)
			bEnd, ok3 := closeAtOrAfter(benchBars, targetTS, 7*86400)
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

func closeAtOrAfter(bars []market.Bar, targetUnix, maxLagSec int64) (float64, bool) {
	maxUnix := targetUnix + maxLagSec
	for _, b := range bars {
		ts := b.CloseTimeMS / 1000
		if ts >= targetUnix && (maxLagSec <= 0 || ts <= maxUnix) && b.Close > 0 {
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
		mkt := accountMarketFor(acc)
		if !forceAll && !isEODWindow(gw.cal, mkt, now) {
			continue
		}
		loc := market.Location(mkt)
		dayKey := now.In(loc).Format("2006-01-02")
		prevReports, _ := gw.ledger.ListEODReports(ctx, acc.AccountID, 30)
		prevEq := acc.Equity
		foundPrev := false
		peakEq := acc.Equity
		for _, pr := range prevReports {
			if pr.ReportDate < dayKey && !foundPrev && pr.Equity > 0 {
				prevEq = pr.Equity
				foundPrev = true
			}
			if pr.Equity > peakEq {
				peakEq = pr.Equity
			}
		}
		var totalFees float64
		var consecSL int
		if filled, ferr := gw.ledger.ListRecentOrderIntentsByStatuses(ctx, acc.AccountID, []string{"FILLED"}, 300); ferr != nil {
			diag.Record(diag.Entry{
				Level:     diag.LevelError,
				Source:    diag.SourceServer,
				Module:    "sched",
				Code:      "EOD_FAIL",
				AccountID: acc.AccountID,
				Detail:    fmt.Sprintf("list recent fills failed: %v", ferr),
			})
		} else {
			for _, fi := range filled {
				fiDay := time.Unix(fi.UpdatedAt, 0).In(loc).Format("2006-01-02")
				if fiDay == dayKey {
					notional := fi.FilledQty * fi.AvgFillPrice
					fee := ledger.EstimateTradeFee(fi.Market, fi.Side, notional)
					fx := gw.FXRate(market.DefaultCurrency(fi.Market), acc.BaseCurrency)
					totalFees += fee * fx
				}
			}
			// Results are newest-first so count trailing consecutive SELL emergency exits.
			for _, fi := range filled {
				if fi.Side == "SELL" && fi.IsEmergencyExit {
					consecSL++
				} else if fi.Side == "SELL" {
					break
				}
			}
		}
		rep, err := gw.ledger.ComputeEODSettlement(ctx, ledger.EODInput{
			ReportDate:            dayKey,
			AccountID:             acc.AccountID,
			PrevEquity:            prevEq,
			PeakEquity:            peakEq,
			TotalFees:             totalFees,
			ConsecutiveStopLosses: consecSL,
		})
		if err != nil {
			diag.Record(diag.Entry{
				Level:     diag.LevelError,
				Source:    diag.SourceServer,
				Module:    "sched",
				Code:      "EOD_FAIL",
				AccountID: acc.AccountID,
				Detail:    fmt.Sprintf("compute EOD settlement failed: %v", err),
			})
			continue
		}
		done++
		if rep.NeedsLLMPostmortem && onPostmortem != nil {
			onPostmortem(rep)
		}
	}
	return done
}

func accountMarketFor(acc ledger.Account) market.Market {
	id := strings.ToLower(acc.AccountID)
	broker := strings.ToLower(acc.Broker)
	switch {
	case strings.HasPrefix(id, "cn_"):
		return market.MarketCN
	case strings.HasPrefix(id, "hk_"):
		return market.MarketHK
	case strings.HasPrefix(id, "us_"), id == "futu_sim", broker == "futu":
		return market.MarketUS
	default:
		return market.MarketCrypto
	}
}

func isEODWindow(cal *market.Calendar, mkt market.Market, now time.Time) bool {
	if cal != nil && !cal.IsTradingDay(mkt, now.UTC()) {
		return false
	}
	local := now.In(market.Location(mkt))
	if cal == nil && mkt != market.MarketCrypto && (local.Weekday() == time.Saturday || local.Weekday() == time.Sunday) {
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

// RunDynamicRiskPass updates MarketRegime caps and sector crowding percentiles from daily benchmark bars.
func RunDynamicRiskPass(ctx context.Context, gw *Gateway, loadDaily DailyCloseLoader) {
	if gw == nil {
		return
	}
	mkts := []market.Market{market.MarketCN, market.MarketHK, market.MarketUS, market.MarketCrypto}
	for _, mkt := range mkts {
		bench := BenchmarkSymbol(mkt)
		var bars []market.Bar
		isDaily := false
		if loadDaily != nil {
			if d1 := loadDaily(ctx, bench); len(d1) >= 14 {
				bars = d1
				isDaily = true
			}
		}
		if len(bars) < 14 && gw.bars != nil {
			if syn, err := gw.bars.Synthesize(bench, "30m"); err == nil && len(syn) >= 14 {
				bars = syn
			}
		}
		if len(bars) < 5 {
			diag.Record(diag.Entry{
				Level:  diag.LevelWarn,
				Source: diag.SourceServer,
				Module: "sched",
				Code:   "REGIME_NO_BARS",
				Symbol: bench,
				Detail: fmt.Sprintf("insufficient bars (%d) for dynamic regime update on %s", len(bars), mkt),
			})
			continue
		}
		adx := market.ComputeADX(bars, 14)
		atr := market.ComputeATR(bars, 14)
		lastClose := bars[len(bars)-1].Close
		volPct := 0.0
		if lastClose > 0 {
			volPct = (atr / lastClose) * 100.0
			if !isDaily {
				// Scale 30m ATR% to approximate daily range (~13 half-hour bars/day) for daily thresholds.
				volPct *= 3.6
			}
		}
		gw.SetMarketRegime(mkt, EvaluateMarketRegime(mkt, adx, volPct))
		// Estimate market crowding percentile from recent volume vs historical median window.
		if len(bars) >= 15 {
			latestVol := bars[len(bars)-1].Volume
			var lower int
			for _, b := range bars[:len(bars)-1] {
				if b.Volume <= latestVol {
					lower++
				}
			}
			pctile := float64(lower) / float64(len(bars)-1) * 100.0
			gw.SetSectorCrowding(string(mkt), pctile)
		}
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
					if !isEODWindow(gw.cal, mkt, now) {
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
