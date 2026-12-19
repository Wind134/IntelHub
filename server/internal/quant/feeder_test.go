package quant

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"intel-hub/internal/market"
)

func TestBarFeederParsersAndFallback(t *testing.T) {
	// 1. Yahoo ticker mapping
	if got := ToYahooTicker("CN:600519.SH"); got != "600519.SS" {
		t.Fatalf("CN SH ticker = %s", got)
	}
	if got := ToYahooTicker("HK:00700.HK"); got != "0700.HK" {
		t.Fatalf("HK ticker = %s", got)
	}
	if got := ToYahooTicker("US:AAPL.US"); got != "AAPL" {
		t.Fatalf("US ticker = %s", got)
	}

	// 2. OKX candles (skips unclosed confirm="0", reverses to ascending)
	okxJSON := []byte(`{"code":"0","data":[
		["1797661860000","101","102","100","101.5","5","500","500","0"],
		["1797661800000","100","101","99","100.5","10","1000","1000","1"],
		["1797661740000","99","100","98","100","8","800","800","1"]
	]}`)
	okxBars, err := ParseOKXCandles("CRYPTO:BTC/USDT", okxJSON)
	if err != nil || len(okxBars) != 2 {
		t.Fatalf("ParseOKXCandles got %d bars err=%v", len(okxBars), err)
	}
	if okxBars[0].CloseTimeMS >= okxBars[1].CloseTimeMS || okxBars[0].Adjusted {
		t.Fatalf("expected ascending unadjusted OKX bars: %+v", okxBars)
	}

	// 3. Tencent m1 OCHL order + UTC+8 conversion
	txJSON := []byte(`{"code":0,"data":{"sh600519":{"m1":[
		["202612181500","1520.98","1516.44","1520.98","1516.44","2283.00",{},"1.83"]
	]}}}`)
	txBars, err := ParseTencentM1("CN:600519.SH", "sh600519", txJSON)
	if err != nil || len(txBars) != 1 {
		t.Fatalf("ParseTencentM1 got %d bars err=%v", len(txBars), err)
	}
	wantUTC := time.Date(2026, 12, 18, 7, 0, 0, 0, time.UTC).UnixMilli() // 15:00 CST -> 07:00 UTC
	if txBars[0].CloseTimeMS != wantUTC || txBars[0].Open != 1520.98 || txBars[0].Close != 1516.44 || txBars[0].Volume != 228300 {
		t.Fatalf("unexpected Tencent bar: %+v (want ts=%d vol=228300)", txBars[0], wantUTC)
	}

	// 4. Binance Vision fallback when OKX returns 500
	okxDown := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer okxDown.Close()
	bnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[[1797661680000,"100","102","99","101","10",1797661739999,"1000"]]`))
	}))
	defer bnSrv.Close()

	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	bs := market.NewBarStore(200, cal)
	gw := NewGateway(nil, nil, fg, bs, cal)
	feeder := NewBarFeeder(gw)
	feeder.okxBaseURL = okxDown.URL
	feeder.binanceBaseURL = bnSrv.URL

	n, err := feeder.WarmSymbol(context.Background(), "CRYPTO:BTC/USDT")
	if err != nil || n != 1 {
		t.Fatalf("expected Binance fallback 1 bar, got n=%d err=%v", n, err)
	}
	if st := fg.Evaluate(market.MarketCrypto); st.Status != "FRESH" {
		t.Fatalf("expected CRYPTO FRESH after live warmup, got %+v", st)
	}

	// 5. External sidecar priority guard: fresh Futu bar blocks feeder overwrite.
	now := time.Now()
	_ = bs.IngestBar(market.Bar{
		Symbol: "HK:00700.HK", Timeframe: "1m", CloseTimeMS: now.UnixMilli(),
		Open: 400, High: 401, Low: 399, Close: 400.5, Volume: 100, Source: "futu",
	})
	if !feeder.hasFreshExternalBar("HK:00700.HK", now) {
		t.Fatalf("expected hasFreshExternalBar true for fresh futu bar")
	}
}

func TestBarFeederTushareParserOverlayAndRateLimit(t *testing.T) {
	// 1. rt_min schema (fields: time, open, close, high, low, vol, amount) in UTC+8
	rtJSON := []byte(`{"code":0,"msg":"","data":{
		"fields":["ts_code","freq","time","open","close","high","low","vol","amount"],
		"items":[["600519.SH","1MIN","2026-12-18 15:00:00",1516.44,1516.44,1516.44,1516.44,228283.0,346177472]]
	}}`)
	rtBars, err := ParseTushareMinBars("CN:600519.SH", rtJSON, "tushare_rt_min")
	if err != nil || len(rtBars) != 1 {
		t.Fatalf("ParseTushareMinBars rt_min got %d bars err=%v", len(rtBars), err)
	}
	wantUTC := time.Date(2026, 12, 18, 7, 0, 0, 0, time.UTC).UnixMilli()
	if rtBars[0].CloseTimeMS != wantUTC || rtBars[0].Close != 1516.44 || rtBars[0].Adjusted {
		t.Fatalf("unexpected rt_min bar: %+v", rtBars[0])
	}

	// 2. stk_mins schema (trade_time) + 65s cooldown guard
	stkJSON := []byte(`{"code":0,"msg":"","data":{
		"fields":["ts_code","trade_time","open","close","high","low","vol","amount"],
		"items":[
			["600519.SH","2026-12-18 14:59:00",1520.98,1520.98,1520.98,1520.98,1000.0,1520980.0],
			["600519.SH","2026-12-18 15:00:00",1520.98,1516.44,1520.98,1516.44,228300.0,346177472.0]
		]
	}}`)
	stkBars, err := ParseTushareMinBars("CN:600519.SH", stkJSON, "tushare_stk_mins")
	if err != nil || len(stkBars) != 2 || stkBars[0].CloseTimeMS >= stkBars[1].CloseTimeMS {
		t.Fatalf("ParseTushareMinBars stk_mins failed: len=%d err=%v", len(stkBars), err)
	}

	tsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(stkJSON)
	}))
	defer tsSrv.Close()
	gw := NewGateway(nil, nil, market.NewFreshnessGuard(nil), market.NewBarStore(200, nil), nil)
	feeder := NewBarFeeder(gw)
	feeder.tushareBaseURL = tsSrv.URL
	feeder.SetTushareToken("test-token")

	if bars, err := feeder.FetchTushareStkMins(context.Background(), "CN:600519.SH", 10); err != nil || len(bars) != 2 {
		t.Fatalf("first stk_mins call failed: len=%d err=%v", len(bars), err)
	}
	if _, err := feeder.FetchTushareStkMins(context.Background(), "CN:600519.SH", 10); err == nil {
		t.Fatalf("expected cooldown error on immediate second stk_mins call")
	}

	// 3. Overlay prefers Tushare rt_min over Yahoo bar with same close timestamp.
	merged := mergeBarsByCloseTime(
		[]market.Bar{{Symbol: "CN:600519.SH", CloseTimeMS: wantUTC, Close: 1516.40, Source: "yahoo_1m"}},
		rtBars,
	)
	if len(merged) != 1 || merged[0].Source != "tushare_rt_min" || merged[0].Close != 1516.44 {
		t.Fatalf("expected tushare_rt_min overlay to win, got %+v", merged)
	}
}

func TestBarFeederRegionPriority(t *testing.T) {
	txSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"sh600519":{"m1":[["202612181500","1520.0","1516.44","1521.0","1515.0","2283",{},"1.8"]]}}}`))
	}))
	defer txSrv.Close()
	yfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"chart":{"result":[{"timestamp":[1797577200],"indicators":{"quote":[{"open":[1520.0],"high":[1521.0],"low":[1515.0],"close":[1516.44],"volume":[100]}]}}]}}`))
	}))
	defer yfSrv.Close()

	gw := NewGateway(nil, nil, market.NewFreshnessGuard(nil), market.NewBarStore(100, nil), nil)
	feeder := NewBarFeeder(gw)
	feeder.tencentBaseURL = txSrv.URL
	feeder.yahooBaseURL = yfSrv.URL

	feeder.SetRegion("cn")
	cnBars, err := feeder.FetchStockBars(context.Background(), "CN:600519.SH")
	if err != nil || len(cnBars) == 0 || cnBars[0].Source != "tencent_1m" {
		t.Fatalf("expected region=cn to prefer tencent_1m, got %+v err=%v", cnBars, err)
	}

	feeder.SetRegion("us")
	usBars, err := feeder.FetchStockBars(context.Background(), "CN:600519.SH")
	if err != nil || len(usBars) == 0 || usBars[0].Source != "yahoo_1m" {
		t.Fatalf("expected region=us to prefer yahoo_1m, got %+v err=%v", usBars, err)
	}
}

func TestLiveBarFeederDataVerification(t *testing.T) {
	if os.Getenv("INTELHUB_LIVE_DATA_VERIFY") != "1" {
		t.Skip("set INTELHUB_LIVE_DATA_VERIFY=1 to run live upstream data verification")
	}
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	bs := market.NewBarStore(market.DefaultRingCapacity, cal)
	gw := NewGateway(nil, nil, fg, bs, cal)
	feeder := NewBarFeeder(gw)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	results := feeder.WarmAll(ctx)
	for _, sym := range CorePresetSymbols() {
		n := results[sym]
		if n == 0 {
			t.Errorf("symbol %s returned 0 bars", sym)
			continue
		}
		rep, err := market.AnalyzeResonance(bs, sym)
		if err != nil {
			t.Errorf("AnalyzeResonance(%s) error: %v", sym, err)
			continue
		}
		if rep.LatestClose <= 0 {
			t.Errorf("symbol %s latest_close invalid: %.4f", sym, rep.LatestClose)
		}
		t.Logf("OK %-15s bars=%4d close=%10.3f 5m=%3d 30m=%3d 1d=%2d ATR=%7.3f ADX=%5.1f score=%3d",
			sym, n, rep.LatestClose, rep.BarsCount5m, rep.BarsCount30m, rep.BarsCount1d, rep.ATR, rep.ADX, rep.Score)
	}
	if st := fg.Evaluate(market.MarketCrypto); st.Status != "FRESH" {
		t.Fatalf("expected live CRYPTO FRESH, got %+v", st)
	}
}

func TestBarFeederEdgeTencentAndWatchlistUniverse(t *testing.T) {
	if !isExternalSidecarSource("edge-tencent") {
		t.Fatalf("expected edge-tencent to be treated as external sidecar source")
	}

	merged := MergeSymbolUniverse([]string{"CN:510300.SH", "cn:000001", "us:tsla", "invalid-no-prefix", "CRYPTO:doge/usdt"})
	found := make(map[string]bool, len(merged))
	for _, s := range merged {
		found[s] = true
	}
	if !found["CN:000001.SZ"] || !found["US:TSLA.US"] || !found["CRYPTO:DOGE/USDT"] {
		t.Fatalf("expected normalized extra symbols in merged universe, got %v", merged)
	}
	if len(merged) != len(CorePresetSymbols())+3 {
		t.Fatalf("expected presets+3 deduplicated symbols, got %d (%v)", len(merged), merged)
	}

	// Verify BarFeeder warms a custom symbol supplied via SetExtraSymbolsProvider.
	txSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"sz000001":{"m1":[["202612181459","11.10","11.20","11.25","11.08","500"]]}}}`))
	}))
	defer txSrv.Close()
	okxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":"0","data":[]}`))
	}))
	defer okxSrv.Close()

	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	bs := market.NewBarStore(market.DefaultRingCapacity, cal)
	gw := NewGateway(nil, nil, fg, bs, cal)
	feeder := NewBarFeeder(gw)
	feeder.SetRegion("cn")
	feeder.tencentBaseURL = txSrv.URL
	feeder.yahooBaseURL = txSrv.URL
	feeder.okxBaseURL = okxSrv.URL
	feeder.binanceBaseURL = okxSrv.URL
	feeder.SetExtraSymbolsProvider(func(context.Context) []string {
		return []string{"CN:000001.SZ"}
	})

	res := feeder.WarmAll(context.Background())
	if res["CN:000001.SZ"] == 0 {
		t.Fatalf("expected custom watchlist symbol CN:000001.SZ warmed, got %+v", res)
	}

	// Verify overseas node (region=us) skips direct Tushare call inside refreshOpenStocks.
	var tushareHits int
	tsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tushareHits++
		_, _ = w.Write([]byte(`{"code":0,"data":{"fields":[],"items":[]}}`))
	}))
	defer tsSrv.Close()
	feeder.SetRegion("us")
	feeder.SetTushareToken("fake-token")
	feeder.tushareBaseURL = tsSrv.URL
	feeder.refreshOpenStocks(context.Background())
	if tushareHits != 0 {
		t.Fatalf("expected region=us to skip direct Tushare call in refreshOpenStocks, got %d hits", tushareHits)
	}
}

func TestBarFeederGetChartBarsCacheAndLiveTailMerge(t *testing.T) {
	var txHits int
	txSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		txHits++
		if strings.Contains(r.URL.Path, "fqkline") {
			_, _ = w.Write([]byte(`{"code":0,"data":{"sh600519":{"day":[["2026-12-17","1500.0","1510.0","1512.0","1498.0","12000"],["2026-12-18","1510.0","1515.0","1520.0","1508.0","15000"]]}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"sh600519":{"m30":[["202612181000","1500.0","1508.0","1510.0","1499.0","300"],["202612181030","1508.0","1512.0","1515.0","1507.0","400"]]}}}`))
	}))
	defer txSrv.Close()

	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	bs := market.NewBarStore(market.DefaultRingCapacity, cal)
	gw := NewGateway(nil, nil, fg, bs, cal)
	feeder := NewBarFeeder(gw)
	feeder.SetRegion("cn")
	feeder.tencentBaseURL = txSrv.URL
	feeder.yahooBaseURL = txSrv.URL

	// Inject a fresher live 1m bar that synthesizes into 10:30 UTC+8 (02:30 UTC) and overrides close to 1516.44.
	liveDT := time.Date(2026, 12, 18, 2, 30, 0, 0, time.UTC)
	_ = bs.IngestBar(market.Bar{
		Symbol: "CN:600519.SH", Timeframe: "1m", CloseTimeMS: liveDT.UnixMilli(),
		Open: 1512.0, High: 1517.0, Low: 1511.0, Close: 1516.44, Volume: 20000,
	})

	bars30, err := feeder.GetChartBars(context.Background(), "CN:600519.SH", "30m", 500)
	if err != nil || len(bars30) != 2 {
		t.Fatalf("expected 2 merged 30m bars, got %+v err=%v", bars30, err)
	}
	if bars30[len(bars30)-1].Close != 1516.44 {
		t.Fatalf("expected live tail override close=1516.44, got %.2f", bars30[len(bars30)-1].Close)
	}

	// Second call must hit cache (txHits stays 1).
	hitsBefore := txHits
	if _, err := feeder.GetChartBars(context.Background(), "CN:600519.SH", "30m", 500); err != nil {
		t.Fatalf("cached GetChartBars failed: %v", err)
	}
	if txHits != hitsBefore {
		t.Fatalf("expected cache hit with no extra HTTP call, before=%d after=%d", hitsBefore, txHits)
	}

	bars1d, err := feeder.GetChartBars(context.Background(), "CN:600519.SH", "1d", 500)
	if err != nil || len(bars1d) != 2 {
		t.Fatalf("expected exactly 2 deduplicated daily bars (live merged into 2026-12-18), got %+v err=%v", bars1d, err)
	}
	if bars1d[1].Close != 1516.44 {
		t.Fatalf("expected merged active daily close=1516.44, got %.2f", bars1d[1].Close)
	}
}

func TestChartTimestampAlignmentAndMergeNoDuplicates(t *testing.T) {
	if got := tencentChartKey("430047.BJ"); got != "bj430047" {
		t.Fatalf("expected .BJ mapped to bj430047, got %q", got)
	}

	// Binance .999 aligns to .000 and merges cleanly with Synthesize.
	openMS := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC).UnixMilli()
	bnCloseMS := openMS + 5*60_000 - 1
	bnBody := []byte(`[[` +
		`1797674400000,"95000","95100","94900","95050","10",` +
		`1797674699999,"950500",10,"0","0","0"]]`)
	bnBars, err := parseBinanceKlinesTF("CRYPTO:BTC/USDT", "5m", bnBody, 0)
	if err != nil || len(bnBars) != 1 {
		t.Fatalf("parseBinanceKlinesTF failed: %+v err=%v", bnBars, err)
	}
	if bnBars[0].CloseTimeMS%1000 != 0 {
		t.Fatalf("expected Binance closeMS aligned to .000, got %d (ref %d)", bnBars[0].CloseTimeMS, bnCloseMS)
	}

	// Partial live bar must NOT clobber earlier complete historical bars.
	cal := market.NewCalendar()
	h1 := market.Bar{Symbol: "US:AAPL.US", Timeframe: "5m", CloseTimeMS: openMS + 5*60_000, Open: 200, High: 205, Low: 199, Close: 204, Volume: 1000}
	h2 := market.Bar{Symbol: "US:AAPL.US", Timeframe: "5m", CloseTimeMS: openMS + 10*60_000, Open: 204, High: 206, Low: 203, Close: 205, Volume: 800}
	l1Partial := market.Bar{Symbol: "US:AAPL.US", Timeframe: "5m", CloseTimeMS: openMS + 5*60_000, Open: 204, High: 204, Low: 204, Close: 204, Volume: 5}
	l2Active := market.Bar{Symbol: "US:AAPL.US", Timeframe: "5m", CloseTimeMS: openMS + 10*60_000, Open: 205, High: 208, Low: 204, Close: 207, Volume: 900}
	merged := mergeChartBars(market.MarketUS, "5m", cal, []market.Bar{h1, h2}, []market.Bar{l1Partial, l2Active})
	if len(merged) != 2 {
		t.Fatalf("expected 2 merged bars, got %d", len(merged))
	}
	if merged[0].Open != 200 || merged[0].Volume != 1000 {
		t.Fatalf("expected earlier historical bar preserved, got %+v", merged[0])
	}
	if merged[1].Open != 204 || merged[1].High != 208 || merged[1].Low != 203 || merged[1].Close != 207 {
		t.Fatalf("expected rightmost active bar OHLC merged, got %+v", merged[1])
	}

	// Yahoo intraday timestamp shifts from open time to close time.
	yhBody := []byte(`{"chart":{"result":[{"timestamp":[1797674400],"indicators":{"quote":[{"open":[200],"high":[202],"low":[199],"close":[201],"volume":[500]}]}}]}}`)
	yhBars, err := parseYahooChartTF("US:AAPL.US", "5m", yhBody)
	if err != nil || len(yhBars) != 1 {
		t.Fatalf("parseYahooChartTF failed: %+v err=%v", yhBars, err)
	}
	if yhBars[0].CloseTimeMS != int64(1797674400)*1000+5*60_000 {
		t.Fatalf("expected Yahoo 5m bar shifted to close time, got %d", yhBars[0].CloseTimeMS)
	}
}
