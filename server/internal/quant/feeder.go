package quant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/market"
)

const (
	defaultOKXCandlesBaseURL     = "https://www.okx.com"
	defaultBinanceVisionBaseURL  = "https://data-api.binance.vision"
	defaultYahooChartBaseURL     = "https://query1.finance.yahoo.com"
	defaultTencentKLineBaseURL   = "https://ifzq.gtimg.cn"
	defaultFeederUserAgent       = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	feederWarmCooldown           = 30 * time.Second
	feederExternalSidecarGuard   = 2 * time.Minute
	feederCryptoRefreshInterval  = 20 * time.Second
	feederStockRefreshInterval   = 60 * time.Second
)

// CorePresetSymbols lists the default four-market symbols warmed automatically on startup.
func CorePresetSymbols() []string {
	return []string{
		"CN:600519.SH", "CN:300750.SZ", "CN:510300.SH",
		"HK:00700.HK", "HK:09988.HK", "HK:03690.HK",
		"US:AAPL.US", "US:NVDA.US", "US:SPY.US",
		"CRYPTO:BTC/USDT", "CRYPTO:ETH/USDT", "CRYPTO:SOL/USDT",
	}
}

// BarFeeder warms and continuously feeds unadjusted 1m OHLCV bars into Gateway.Bars
// without replacing fresher external sidecar feeds (e.g. Futu OpenD / CN-Edge).
type BarFeeder struct {
	gw             *Gateway
	client         *http.Client
	okxBaseURL     string
	binanceBaseURL string
	yahooBaseURL   string
	tencentBaseURL string

	mu       sync.Mutex
	warmedAt map[string]time.Time
}

func NewBarFeeder(gw *Gateway) *BarFeeder {
	return &BarFeeder{
		gw:             gw,
		client:         &http.Client{Timeout: 8 * time.Second},
		okxBaseURL:     defaultOKXCandlesBaseURL,
		binanceBaseURL: defaultBinanceVisionBaseURL,
		yahooBaseURL:   defaultYahooChartBaseURL,
		tencentBaseURL: defaultTencentKLineBaseURL,
		warmedAt:       make(map[string]time.Time),
	}
}

// ToYahooTicker maps canonical symbols (CN/HK/US) to Yahoo Finance chart tickers.
func ToYahooTicker(canonSym string) string {
	canon, mkt, code, err := market.NormalizeSymbol(canonSym)
	if err != nil {
		return strings.TrimSpace(canonSym)
	}
	_ = canon
	switch mkt {
	case market.MarketCN:
		if strings.HasSuffix(code, ".SH") {
			return strings.TrimSuffix(code, ".SH") + ".SS"
		}
		return code
	case market.MarketHK:
		num := strings.TrimSuffix(code, ".HK")
		if len(num) == 5 && strings.HasPrefix(num, "0") {
			num = num[1:]
		}
		return num + ".HK"
	case market.MarketUS:
		return strings.TrimSuffix(code, ".US")
	default:
		return code
	}
}

func isExternalSidecarSource(src string) bool {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "futu", "akshare", "baostock", "baostock_5m", "edge-collector":
		return true
	default:
		return false
	}
}

func (f *BarFeeder) hasFreshExternalBar(canonSym string, now time.Time) bool {
	if f.gw == nil || f.gw.bars == nil {
		return false
	}
	b, ok := f.gw.bars.LatestBar(canonSym)
	if !ok || !isExternalSidecarSource(b.Source) {
		return false
	}
	return now.Sub(time.UnixMilli(b.CloseTimeMS)) < feederExternalSidecarGuard
}

func (f *BarFeeder) doGET(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultFeederUserAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, rawURL)
	}
	return body, nil
}

// ParseOKXCandles parses OKX V5 /api/v5/market/candles rows into ascending unadjusted 1m bars.
func ParseOKXCandles(canonSym string, body []byte) ([]market.Bar, error) {
	var payload struct {
		Code string     `json:"code"`
		Msg  string     `json:"msg"`
		Data [][]string `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Code != "" && payload.Code != "0" {
		return nil, fmt.Errorf("okx code %s: %s", payload.Code, payload.Msg)
	}
	bars := make([]market.Bar, 0, len(payload.Data))
	for _, row := range payload.Data {
		if len(row) < 6 {
			continue
		}
		// Keep only closed candles when confirm flag is present ("0" = still forming).
		if len(row) >= 9 && row[8] == "0" {
			continue
		}
		openMS, err := strconv.ParseInt(row[0], 10, 64)
		if err != nil || openMS <= 0 {
			continue
		}
		o, err1 := strconv.ParseFloat(row[1], 64)
		h, err2 := strconv.ParseFloat(row[2], 64)
		l, err3 := strconv.ParseFloat(row[3], 64)
		c, err4 := strconv.ParseFloat(row[4], 64)
		v, _ := strconv.ParseFloat(row[5], 64)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || o <= 0 || h <= 0 || l <= 0 || c <= 0 {
			continue
		}
		if h < o || h < c {
			h = math.Max(h, math.Max(o, c))
		}
		if l > o || l > c {
			l = math.Min(l, math.Min(o, c))
		}
		var turnover float64
		if len(row) >= 7 {
			turnover, _ = strconv.ParseFloat(row[6], 64)
		}
		b := market.Bar{
			Symbol:      canonSym,
			Timeframe:   "1m",
			CloseTimeMS: openMS + 60_000,
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      math.Max(0, v),
			Turnover:    math.Max(0, turnover),
			Adjusted:    false,
			Source:      "okx_1m",
		}
		if b.Valid() == nil {
			bars = append(bars, b)
		}
	}
	sortBarsAsc(bars)
	return bars, nil
}

// ParseBinanceKlines parses Binance Vision /api/v3/klines rows into ascending unadjusted 1m bars.
func ParseBinanceKlines(canonSym string, body []byte, nowMS int64) ([]market.Bar, error) {
	var rows [][]json.RawMessage
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	bars := make([]market.Bar, 0, len(rows))
	for _, r := range rows {
		if len(r) < 7 {
			continue
		}
		var closeMS int64
		if err := json.Unmarshal(r[6], &closeMS); err != nil || closeMS <= 0 {
			continue
		}
		if nowMS > 0 && closeMS > nowMS {
			continue
		}
		o := parseJSONFloat(r[1])
		h := parseJSONFloat(r[2])
		l := parseJSONFloat(r[3])
		c := parseJSONFloat(r[4])
		v := parseJSONFloat(r[5])
		if o <= 0 || h <= 0 || l <= 0 || c <= 0 {
			continue
		}
		if h < o || h < c {
			h = math.Max(h, math.Max(o, c))
		}
		if l > o || l > c {
			l = math.Min(l, math.Min(o, c))
		}
		var turnover float64
		if len(r) >= 8 {
			turnover = parseJSONFloat(r[7])
		}
		b := market.Bar{
			Symbol:      canonSym,
			Timeframe:   "1m",
			CloseTimeMS: closeMS,
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      math.Max(0, v),
			Turnover:    math.Max(0, turnover),
			Adjusted:    false,
			Source:      "binance_1m",
		}
		if b.Valid() == nil {
			bars = append(bars, b)
		}
	}
	sortBarsAsc(bars)
	return bars, nil
}

// ParseYahooChart parses Yahoo Finance v8 chart JSON into ascending unadjusted 1m bars.
func ParseYahooChart(canonSym string, body []byte) ([]market.Bar, error) {
	var payload struct {
		Chart struct {
			Result []struct {
				Timestamp  []int64 `json:"timestamp"`
				Indicators struct {
					Quote []struct {
						Open   []*float64 `json:"open"`
						High   []*float64 `json:"high"`
						Low    []*float64 `json:"low"`
						Close  []*float64 `json:"close"`
						Volume []*float64 `json:"volume"`
					} `json:"quote"`
				} `json:"indicators"`
			} `json:"result"`
		} `json:"chart"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if len(payload.Chart.Result) == 0 || len(payload.Chart.Result[0].Indicators.Quote) == 0 {
		return nil, fmt.Errorf("yahoo chart empty result for %s", canonSym)
	}
	res := payload.Chart.Result[0]
	q := res.Indicators.Quote[0]
	bars := make([]market.Bar, 0, len(res.Timestamp))
	for i, ts := range res.Timestamp {
		if ts <= 0 || i >= len(q.Open) || i >= len(q.High) || i >= len(q.Low) || i >= len(q.Close) {
			continue
		}
		if q.Open[i] == nil || q.High[i] == nil || q.Low[i] == nil || q.Close[i] == nil {
			continue
		}
		o, h, l, c := *q.Open[i], *q.High[i], *q.Low[i], *q.Close[i]
		if o <= 0 || h <= 0 || l <= 0 || c <= 0 {
			continue
		}
		if h < o || h < c {
			h = math.Max(h, math.Max(o, c))
		}
		if l > o || l > c {
			l = math.Min(l, math.Min(o, c))
		}
		var vol float64
		if i < len(q.Volume) && q.Volume[i] != nil && *q.Volume[i] > 0 {
			vol = *q.Volume[i]
		}
		b := market.Bar{
			Symbol:      canonSym,
			Timeframe:   "1m",
			CloseTimeMS: ts * 1000,
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      vol,
			Adjusted:    false,
			Source:      "yahoo_1m",
		}
		if b.Valid() == nil {
			bars = append(bars, b)
		}
	}
	sortBarsAsc(bars)
	return bars, nil
}

// ParseTencentM1 parses Tencent ifzq mkline m1 rows ([time, open, close, high, low, volume]) in UTC+8.
func ParseTencentM1(canonSym, txKey string, body []byte) ([]market.Bar, error) {
	var payload struct {
		Code int                        `json:"code"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	rawSym, ok := payload.Data[txKey]
	if !ok {
		return nil, fmt.Errorf("tencent mkline missing key %s", txKey)
	}
	var symObj struct {
		M1 [][]json.RawMessage `json:"m1"`
	}
	if err := json.Unmarshal(rawSym, &symObj); err != nil {
		return nil, err
	}
	bars := make([]market.Bar, 0, len(symObj.M1))
	for _, r := range symObj.M1 {
		if len(r) < 6 {
			continue
		}
		var tsStr string
		if err := json.Unmarshal(r[0], &tsStr); err != nil || len(tsStr) < 12 {
			continue
		}
		dt, err := time.ParseInLocation("200601021504", tsStr[:12], shanghaiTZ)
		if err != nil {
			continue
		}
		// Tencent mkline uses OCHL order: [time, open, close, high, low, volume].
		o := parseJSONFloat(r[1])
		c := parseJSONFloat(r[2])
		h := parseJSONFloat(r[3])
		l := parseJSONFloat(r[4])
		v := parseJSONFloat(r[5])
		if o <= 0 || h <= 0 || l <= 0 || c <= 0 {
			continue
		}
		if h < o || h < c {
			h = math.Max(h, math.Max(o, c))
		}
		if l > o || l > c {
			l = math.Min(l, math.Min(o, c))
		}
		b := market.Bar{
			Symbol:      canonSym,
			Timeframe:   "1m",
			CloseTimeMS: dt.UTC().UnixMilli(),
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      math.Max(0, v),
			Adjusted:    false,
			Source:      "tencent_1m",
		}
		if b.Valid() == nil {
			bars = append(bars, b)
		}
	}
	sortBarsAsc(bars)
	return bars, nil
}

func parseJSONFloat(raw json.RawMessage) float64 {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return v
	}
	var f float64
	_ = json.Unmarshal(raw, &f)
	return f
}

func sortBarsAsc(bars []market.Bar) {
	sort.Slice(bars, func(i, j int) bool {
		return bars[i].CloseTimeMS < bars[j].CloseTimeMS
	})
}

// FetchCryptoBars fetches unadjusted 1m candles from OKX V5 with Binance Vision fallback.
func (f *BarFeeder) FetchCryptoBars(ctx context.Context, canonSym string, limit int) ([]market.Bar, bool, error) {
	_, _, code, err := market.NormalizeSymbol(canonSym)
	if err != nil {
		return nil, false, err
	}
	if limit <= 0 || limit > 300 {
		limit = 240
	}
	parts := strings.SplitN(code, "/", 2)
	if len(parts) != 2 {
		return nil, false, fmt.Errorf("invalid crypto pair %s", code)
	}
	okxInst := parts[0] + "-" + parts[1]
	okxURL := fmt.Sprintf("%s/api/v5/market/candles?instId=%s&bar=1m&limit=%d", f.okxBaseURL, url.QueryEscape(okxInst), limit)
	if body, err := f.doGET(ctx, okxURL); err == nil {
		if bars, perr := ParseOKXCandles(canonSym, body); perr == nil && len(bars) > 0 {
			return bars, true, nil
		}
	}
	bnPair := parts[0] + parts[1]
	bnURL := fmt.Sprintf("%s/api/v3/klines?symbol=%s&interval=1m&limit=%d", f.binanceBaseURL, url.QueryEscape(bnPair), limit)
	body, err := f.doGET(ctx, bnURL)
	if err != nil {
		return nil, false, err
	}
	bars, err := ParseBinanceKlines(canonSym, body, time.Now().UnixMilli())
	if err != nil {
		return nil, false, err
	}
	return bars, len(bars) > 0, nil
}

// FetchStockBars fetches unadjusted 1m bars from Yahoo Finance with Tencent fallback for CN symbols.
func (f *BarFeeder) FetchStockBars(ctx context.Context, canonSym string) ([]market.Bar, error) {
	canon, mkt, code, err := market.NormalizeSymbol(canonSym)
	if err != nil {
		return nil, err
	}
	ticker := ToYahooTicker(canon)
	yfURL := fmt.Sprintf("%s/v8/finance/chart/%s?interval=1m&range=5d", f.yahooBaseURL, url.QueryEscape(ticker))
	body, yfErr := f.doGET(ctx, yfURL)
	if yfErr == nil {
		if bars, perr := ParseYahooChart(canon, body); perr == nil && len(bars) > 0 {
			return bars, nil
		} else if perr != nil {
			yfErr = perr
		}
	}
	if mkt == market.MarketCN {
		txPrefix := "sz"
		if strings.HasSuffix(code, ".SH") {
			txPrefix = "sh"
		}
		digits := strings.SplitN(code, ".", 2)[0]
		txKey := txPrefix + digits
		txURL := fmt.Sprintf("%s/appstock/app/kline/mkline?param=%s,m1,,240", f.tencentBaseURL, txKey)
		if tBody, tErr := f.doGET(ctx, txURL); tErr == nil {
			if bars, perr := ParseTencentM1(canon, txKey, tBody); perr == nil && len(bars) > 0 {
				return bars, nil
			}
		}
	}
	if yfErr != nil {
		return nil, yfErr
	}
	return nil, fmt.Errorf("no bars returned for %s", canon)
}

func (f *BarFeeder) ingestBars(canonSym string, mkt market.Market, bars []market.Bar, markLive bool) int {
	if f.gw == nil || f.gw.bars == nil || len(bars) == 0 {
		return 0
	}
	count := 0
	for _, b := range bars {
		if err := f.gw.bars.IngestBar(b); err == nil {
			count++
		}
	}
	if markLive && f.gw.freshness != nil {
		f.gw.freshness.RecordTick(mkt, canonSym, time.Now())
	} else if f.gw.freshness != nil {
		// Record actual bar close timestamp for historical warmup so closed/old bars never fake FRESH.
		last := bars[len(bars)-1]
		f.gw.freshness.RecordTick(mkt, canonSym, time.UnixMilli(last.CloseTimeMS))
	}
	return count
}

// WarmSymbol fetches and ingests bars for a single symbol with per-symbol cooldown protection.
func (f *BarFeeder) WarmSymbol(ctx context.Context, rawSym string) (int, error) {
	if f == nil || f.gw == nil {
		return 0, nil
	}
	canon, mkt, _, err := market.NormalizeSymbol(rawSym)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	if f.hasFreshExternalBar(canon, now) {
		return 0, nil
	}
	f.mu.Lock()
	if prev, ok := f.warmedAt[canon]; ok && now.Sub(prev) < feederWarmCooldown {
		f.mu.Unlock()
		return 0, nil
	}
	f.warmedAt[canon] = now
	f.mu.Unlock()

	if mkt == market.MarketCrypto {
		bars, liveOK, err := f.FetchCryptoBars(ctx, canon, 240)
		if err != nil {
			return 0, err
		}
		return f.ingestBars(canon, mkt, bars, liveOK), nil
	}
	bars, err := f.FetchStockBars(ctx, canon)
	if err != nil {
		return 0, err
	}
	markLive := f.gw.cal != nil && f.gw.cal.IsTradingSession(mkt, now) && now.Sub(time.UnixMilli(bars[len(bars)-1].CloseTimeMS)) < 5*time.Minute
	return f.ingestBars(canon, mkt, bars, markLive), nil
}

// WarmAll concurrently warms every preset symbol across all four markets (bounded at 4 workers).
func (f *BarFeeder) WarmAll(ctx context.Context) map[string]int {
	symbols := CorePresetSymbols()
	results := make(map[string]int, len(symbols))
	var resMu sync.Mutex
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, sym := range symbols {
		wg.Add(1)
		go func(s string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			n, err := f.WarmSymbol(cctx, s)
			if err != nil {
				log.Printf("[bar-feeder] warm %s failed: %v", s, err)
				return
			}
			resMu.Lock()
			results[s] = n
			resMu.Unlock()
		}(sym)
	}
	wg.Wait()
	return results
}

func (f *BarFeeder) refreshCrypto(ctx context.Context) {
	for _, sym := range CorePresetSymbols() {
		canon, mkt, _, err := market.NormalizeSymbol(sym)
		if err != nil || mkt != market.MarketCrypto {
			continue
		}
		if f.hasFreshExternalBar(canon, time.Now()) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		bars, liveOK, err := f.FetchCryptoBars(cctx, canon, 5)
		cancel()
		if err == nil && len(bars) > 0 {
			f.ingestBars(canon, mkt, bars, liveOK)
		}
	}
}

func (f *BarFeeder) refreshOpenStocks(ctx context.Context) {
	now := time.Now()
	for _, sym := range CorePresetSymbols() {
		canon, mkt, _, err := market.NormalizeSymbol(sym)
		if err != nil || mkt == market.MarketCrypto {
			continue
		}
		if f.gw.cal != nil && !f.gw.cal.IsTradingSession(mkt, now) {
			continue
		}
		if f.hasFreshExternalBar(canon, now) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		bars, err := f.FetchStockBars(cctx, canon)
		cancel()
		if err == nil && len(bars) > 0 {
			f.ingestBars(canon, mkt, bars, true)
		}
	}
}

// Start launches background warmup and periodic live bar refresh loops until ctx is cancelled.
func (f *BarFeeder) Start(ctx context.Context) {
	if f == nil || f.gw == nil {
		return
	}
	go func() {
		res := f.WarmAll(ctx)
		log.Printf("[bar-feeder] initial warmup finished (%d/%d symbols loaded)", len(res), len(CorePresetSymbols()))
	}()
	go func() {
		cryptoTicker := time.NewTicker(feederCryptoRefreshInterval)
		stockTicker := time.NewTicker(feederStockRefreshInterval)
		defer cryptoTicker.Stop()
		defer stockTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-cryptoTicker.C:
				f.refreshCrypto(ctx)
			case <-stockTicker.C:
				f.refreshOpenStocks(ctx)
			}
		}
	}()
}
