package quant

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"intel-hub/internal/market"
)

func makeSynthetic4HBars(n int, mode string) []Bar4H {
	baseMS := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	bars := make([]Bar4H, 0, n)
	price := 100.0
	for i := 0; i < n; i++ {
		var ret, rangePct, takerRatio float64
		switch mode {
		case "trend_then_crash":
			if i < n-30 {
				// Steady upward drift with shallow dips
				if i%4 == 0 {
					ret = -0.002
					takerRatio = 0.48
				} else {
					ret = 0.008
					takerRatio = 0.62
				}
				rangePct = 0.009
			} else {
				// Sharp downside crash regime
				if i%2 == 0 {
					ret = -0.045
					takerRatio = 0.25
				} else {
					ret = -0.020
					takerRatio = 0.30
				}
				rangePct = 0.060
			}
		case "crash_then_bull_breakout":
			if i < n-30 {
				if i%2 == 0 {
					ret = -0.030
					takerRatio = 0.30
				} else {
					ret = 0.005
					takerRatio = 0.45
				}
				rangePct = 0.045
			} else {
				// Strong bullish breakout: big green candles + strong taker buying
				ret = 0.022
				rangePct = 0.026
				takerRatio = 0.72
			}
		default: // chop_then_calm_up
			if i < n-30 {
				if i%2 == 0 {
					ret = -0.022
					takerRatio = 0.33
				} else {
					ret = -0.005
					takerRatio = 0.42
				}
				rangePct = 0.035
			} else {
				ret = 0.007
				rangePct = 0.008
				takerRatio = 0.64
			}
		}

		open := price
		closePx := math.Max(1.0, open*(1.0+ret))
		hi := math.Max(open, closePx) * (1.0 + rangePct*0.25)
		lo := math.Min(open, closePx) * (1.0 - rangePct*0.25)
		vol := 1000.0 + float64(i%7)*50.0
		openMS := baseMS + int64(i)*cryptoWeatherBucket4HMS
		bars = append(bars, Bar4H{
			OpenTimeMS:  openMS,
			CloseTimeMS: openMS + cryptoWeatherBucket4HMS - 1,
			Open:        open,
			High:        hi,
			Low:         lo,
			Close:       closePx,
			Volume:      vol,
			TakerBuyVol: vol * takerRatio,
		})
		price = closePx
	}
	return bars
}

func TestEvaluateCryptoWeatherItem_RegimesAndAsymmetricBull(t *testing.T) {
	crashBars := makeSynthetic4HBars(120, "trend_then_crash")
	crashItem := EvaluateCryptoWeatherItem("CRYPTO:BTC/USDT", crashBars, "binance_4h", true, 40, -2, "")
	if crashItem.State != weatherCodeHighRisk {
		t.Fatalf("expected crash regime to be HIGH_RISK, got %s (%s %.1f%%)", crashItem.State, crashItem.StateLabel, crashItem.StateProbPct)
	}
	if crashItem.BuyAllowed {
		t.Fatalf("expected HIGH_RISK regime to block new buys")
	}

	calmUpBars := makeSynthetic4HBars(120, "chop_then_calm_up")
	upItem := EvaluateCryptoWeatherItem("CRYPTO:SOL/USDT", calmUpBars, "binance_4h", true, 22, -4, "")
	if upItem.State != weatherCodeTrendUp {
		t.Fatalf("expected calm rally to be TREND_UP, got %s (%s %.1f%%)", upItem.State, upItem.StateLabel, upItem.StateProbPct)
	}
	if !upItem.BuyAllowed {
		t.Fatalf("expected calm TREND_UP with low fear to allow buys, tip=%s", upItem.ActionTip)
	}

	bullBreakBars := makeSynthetic4HBars(120, "crash_then_bull_breakout")
	bullItem := EvaluateCryptoWeatherItem("CRYPTO:ETH/USDT", bullBreakBars, "binance_4h", true, 50, 2, "")
	if bullItem.State == weatherCodeHighRisk {
		t.Fatalf("expected asymmetric bull breakout NOT to be misclassified as HIGH_RISK, got %+v", bullItem)
	}
}

func TestBuildPlainWeatherTip_FngGuards(t *testing.T) {
	allowed, tip := buildPlainWeatherTip(weatherCodeTrendUp, 12.0, true, 80, 5, "")
	if allowed || !strings.Contains(tip, "极度贪婪") {
		t.Fatalf("expected extreme greed to pause buys, got allowed=%v tip=%s", allowed, tip)
	}

	allowed, tip = buildPlainWeatherTip(weatherCodeTrendUp, 12.0, true, 32, -22, "")
	if allowed || !strings.Contains(tip, "近 5 日情绪急剧降温") {
		t.Fatalf("expected 5d sentiment crash to pause buys, got allowed=%v tip=%s", allowed, tip)
	}

	allowed, tip = buildPlainWeatherTip(weatherCodeTrendUp, 15.0, true, 20, -5, "Ledger旧版漏洞危及BTC资金")
	if allowed || !strings.Contains(tip, "负面风险消息") {
		t.Fatalf("expected coin news warning to block buys, got allowed=%v tip=%s", allowed, tip)
	}
}

func TestDetectCoinNegativeWarning_CoinOnlyIgnoresMacro(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC).Unix()
	news := []WeatherNewsItem{
		{
			Title:       "波斯湾一LNG运输船遭不明抛射物击中",
			Summary:     "国际原油价格短线波动",
			Score:       9,
			PublishedAt: now - 3600,
			CreatedAt:   now - 3500,
		},
		{
			Title:       "Ledger旧版漏洞危及BTC资金安全",
			Summary:     "安全团队提醒升级固件",
			Score:       8,
			PublishedAt: now - 7200,
			CreatedAt:   now - 7000,
		},
		{
			Title:       "古老的BTC交易所黑客事件",
			Summary:     "超过12小时前的历史消息",
			Score:       10,
			PublishedAt: now - 86400,
			CreatedAt:   now - 86400,
		},
	}

	btcWarn := DetectCoinNegativeWarning("CRYPTO:BTC/USDT", news, now)
	if btcWarn != "Ledger旧版漏洞危及BTC资金安全" {
		t.Fatalf("expected BTC warning to match Ledger exploit only, got %q", btcWarn)
	}
	solWarn := DetectCoinNegativeWarning("CRYPTO:SOL/USDT", news, now)
	if solWarn != "" {
		t.Fatalf("expected SOL not to trigger on BTC-only or macro geopolitical news, got %q", solWarn)
	}
}

func TestEvalStrategySignal_CryptoMarkovFngStrategies(t *testing.T) {
	bars5 := make([]market.Bar, 20)
	price := 100.0
	for i := 0; i < 20; i++ {
		if i > 10 {
			price -= 0.4
		} else {
			price += 0.1
		}
		bars5[i] = market.Bar{Close: price}
	}
	rep := market.ResonanceReport{
		LatestClose:       price,
		SuggestedStopLoss: price * 0.96,
		EMA21_5m:          price * 1.005,
		MacroTrendUp:      true,
		Score:             72,
	}

	goodWeather := &CryptoWeatherItem{
		Symbol:          "CRYPTO:BTC/USDT",
		State:           weatherCodeTrendUp,
		StateLabel:      weatherLabelTrendUp,
		StateProbPct:    78.0,
		NextRiskProbPct: 14.0,
		BuyAllowed:      true,
	}
	hit, reason, _ := evalStrategySignal("CryptoMarkovFngGuard", StrategyContext{
		Report:        rep,
		Bars5m:        bars5,
		CryptoWeather: goodWeather,
		FngAvailable:  true,
		FngValue:      35,
		FngChange5D:   -3,
	})
	if !hit || !strings.Contains(reason, "平稳上涨") {
		t.Fatalf("expected CryptoMarkovFngGuard hit, got hit=%v reason=%q", hit, reason)
	}

	blockedWeather := &CryptoWeatherItem{
		Symbol:          "CRYPTO:BTC/USDT",
		State:           weatherCodeHighRisk,
		StateLabel:      weatherLabelHighRisk,
		StateProbPct:    82.0,
		NextRiskProbPct: 68.0,
		BuyAllowed:      false,
	}
	hit, _, wn := evalStrategySignal("CryptoMarkovFngGuard", StrategyContext{
		Report:        rep,
		Bars5m:        bars5,
		CryptoWeather: blockedWeather,
	})
	if hit || wn == "" {
		t.Fatalf("expected CryptoMarkovFngGuard blocked in HIGH_RISK, got hit=%v wn=%q", hit, wn)
	}

	// Sniper hits when TREND_UP, risk < 22, FNG <= 68, deep RSI pullback
	hit, _, _ = evalStrategySignal("CryptoMarkovFngSniper", StrategyContext{
		Report:        rep,
		Bars5m:        bars5,
		CryptoWeather: goodWeather,
		FngAvailable:  true,
		FngValue:      42,
	})
	if !hit {
		t.Fatalf("expected CryptoMarkovFngSniper hit on oversold pullback in low-risk trend")
	}

	// Sniper blocks when FNG > 68
	hit, _, wn = evalStrategySignal("CryptoMarkovFngSniper", StrategyContext{
		Report:        rep,
		Bars5m:        bars5,
		CryptoWeather: goodWeather,
		FngAvailable:  true,
		FngValue:      71,
	})
	if hit || wn == "" {
		t.Fatalf("expected CryptoMarkovFngSniper blocked when FNG=71")
	}
}

func TestCryptoWeatherService_SnapshotBinanceAndOKXFallback(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	bars := makeSynthetic4HBars(80, "chop_then_calm_up")

	bnRows := make([][]any, 0, len(bars))
	for _, b := range bars {
		bnRows = append(bnRows, []any{
			b.OpenTimeMS,
			fmt.Sprintf("%.4f", b.Open),
			fmt.Sprintf("%.4f", b.High),
			fmt.Sprintf("%.4f", b.Low),
			fmt.Sprintf("%.4f", b.Close),
			fmt.Sprintf("%.2f", b.Volume),
			b.CloseTimeMS,
			"0", 0,
			fmt.Sprintf("%.2f", b.TakerBuyVol),
		})
	}
	okxRows := make([][]string, 0, len(bars))
	for i := len(bars) - 1; i >= 0; i-- {
		b := bars[i]
		okxRows = append(okxRows, []string{
			fmt.Sprintf("%d", b.OpenTimeMS),
			fmt.Sprintf("%.4f", b.Open),
			fmt.Sprintf("%.4f", b.High),
			fmt.Sprintf("%.4f", b.Low),
			fmt.Sprintf("%.4f", b.Close),
			fmt.Sprintf("%.2f", b.Volume),
		})
	}

	bnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sym := r.URL.Query().Get("symbol")
		if sym == "SOLUSDT" {
			http.Error(w, "unavailable", http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(bnRows)
	}))
	defer bnSrv.Close()

	okxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": "0", "data": okxRows})
	}))
	defer okxSrv.Close()

	fngSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{
				{"value": "24", "timestamp": "1798329600"},
				{"value": "26", "timestamp": "1798243200"},
				{"value": "28", "timestamp": "1798156800"},
				{"value": "29", "timestamp": "1798070400"},
				{"value": "30", "timestamp": "1797984000"},
				{"value": "31", "timestamp": "1797897600"},
			},
		})
	}))
	defer fngSrv.Close()

	svc := NewCryptoWeatherService(nil, func(ctx context.Context) []WeatherNewsItem {
		return []WeatherNewsItem{{
			Title:       "ETH 钱包插件漏洞被黑客攻击",
			Score:       9,
			PublishedAt: now.Unix() - 1800,
			CreatedAt:   now.Unix() - 1800,
		}}
	})
	svc.SetEndpoints(bnSrv.URL, okxSrv.URL, fngSrv.URL)
	svc.SetClock(func() time.Time { return now })

	snap := svc.Snapshot(context.Background(), true)
	if !snap.FngAvailable || snap.FngValue != 24 || snap.FngChange5D != -7 || snap.FngLabel != "极度恐慌" {
		t.Fatalf("unexpected FNG snapshot: %+v", snap)
	}
	if len(snap.Items) != 3 {
		t.Fatalf("expected 3 default crypto items, got %d", len(snap.Items))
	}
	bySym := map[string]CryptoWeatherItem{}
	for _, it := range snap.Items {
		bySym[it.Symbol] = it
	}
	if bySym["CRYPTO:BTC/USDT"].Source != "binance_4h" {
		t.Fatalf("expected BTC to use binance_4h, got %s", bySym["CRYPTO:BTC/USDT"].Source)
	}
	if bySym["CRYPTO:SOL/USDT"].Source != "okx_4h" {
		t.Fatalf("expected SOL to fallback to okx_4h, got %s", bySym["CRYPTO:SOL/USDT"].Source)
	}
	if bySym["CRYPTO:ETH/USDT"].NewsWarning == "" || bySym["CRYPTO:ETH/USDT"].BuyAllowed {
		t.Fatalf("expected ETH warning to block buys, got %+v", bySym["CRYPTO:ETH/USDT"])
	}
	if _, ok := svc.CachedSnapshot(); !ok {
		t.Fatalf("expected CachedSnapshot to return populated snapshot")
	}
}

func TestCryptoWeatherService_ConcurrentOrderAndStaleCache(t *testing.T) {
	now := time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)
	baseMS := now.Add(-120 * 4 * time.Hour).UnixMilli()
	makeRows := func(basePx float64) [][]any {
		rows := make([][]any, 0, 80)
		px := basePx
		for i := 0; i < 80; i++ {
			openMS := baseMS + int64(i*4*3600*1000)
			closeMS := openMS + 4*3600*1000 - 1
			px *= 1.002
			rows = append(rows, []any{openMS, px, px * 1.01, px * 0.99, px, 100.0, closeMS, 0, 0, 60.0})
		}
		return rows
	}

	bnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sym := r.URL.Query().Get("symbol")
		if sym == "BTCUSDT" {
			time.Sleep(40 * time.Millisecond) // intentionally slower than ETH/SOL to verify deterministic ordering
		}
		_ = json.NewEncoder(w).Encode(makeRows(100))
	}))
	defer bnSrv.Close()

	fngSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"value": "50", "timestamp": "1798329600"}},
		})
	}))
	defer fngSrv.Close()

	svc := NewCryptoWeatherService(nil, nil)
	svc.SetEndpoints(bnSrv.URL, bnSrv.URL, fngSrv.URL)
	svc.SetClock(func() time.Time { return now })

	snap := svc.Snapshot(context.Background(), true)
	if len(snap.Items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(snap.Items))
	}
	wantOrder := []string{"CRYPTO:BTC/USDT", "CRYPTO:ETH/USDT", "CRYPTO:SOL/USDT"}
	for i, want := range wantOrder {
		if snap.Items[i].Symbol != want {
			t.Fatalf("expected item[%d]=%s, got %s", i, want, snap.Items[i].Symbol)
		}
	}

	// Advance clock beyond 15m TTL: CachedSnapshot must return stale data immediately and trigger async refresh.
	prevUpdated := snap.UpdatedAt
	nextNow := now.Add(20 * time.Minute)
	svc.SetClock(func() time.Time { return nextNow })
	start := time.Now()
	cached, ok := svc.CachedSnapshot()
	elapsed := time.Since(start)
	if !ok || cached.UpdatedAt != prevUpdated || elapsed > 30*time.Millisecond {
		t.Fatalf("expected immediate stale cache hit, ok=%v updated=%d elapsed=%v", ok, cached.UpdatedAt, elapsed)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		refreshed, rok := svc.CachedSnapshot()
		if rok && refreshed.UpdatedAt == nextNow.Unix() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected background refresh to update cache timestamp to %d", nextNow.Unix())
}
