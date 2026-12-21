package quant

import (
	"bytes"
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

	"intel-hub/internal/diag"
	"intel-hub/internal/market"
)

const (
	defaultOKXCandlesBaseURL     = "https://www.okx.com"
	defaultBinanceVisionBaseURL  = "https://data-api.binance.vision"
	defaultYahooChartBaseURL     = "https://query1.finance.yahoo.com"
	defaultTencentKLineBaseURL   = "https://ifzq.gtimg.cn"
	defaultTushareBaseURL        = "https://api.tushare.pro"
	defaultFeederUserAgent       = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	feederWarmCooldown           = 30 * time.Second
	feederTushareStkMinsCooldown = 65 * time.Second
	feederExternalSidecarGuard   = 2 * time.Minute
	feederCryptoRefreshInterval  = 20 * time.Second
	feederStockRefreshInterval   = 60 * time.Second
	maxUniverseSymbols           = 60
	maxChartCacheEntries         = 192
)

// ExtraSymbolsProvider supplies additional user-watched symbols merged with core presets.
type ExtraSymbolsProvider func(ctx context.Context) []string

// MergeSymbolUniverse combines core preset symbols with canonicalized extra symbols,
// deduplicating in order and bounding total size to protect upstream rate limits.
func MergeSymbolUniverse(extra []string) []string {
	seen := make(map[string]bool, maxUniverseSymbols)
	out := make([]string, 0, maxUniverseSymbols)
	add := func(raw string) {
		if len(out) >= maxUniverseSymbols {
			return
		}
		canon, _, _, err := market.NormalizeSymbol(raw)
		if err != nil || seen[canon] {
			return
		}
		seen[canon] = true
		out = append(out, canon)
	}
	for _, s := range CorePresetSymbols() {
		add(s)
	}
	for _, s := range extra {
		add(s)
	}
	return out
}

// CorePresetSymbols lists the default four-market symbols warmed automatically on startup.
func CorePresetSymbols() []string {
	return []string{
		"CN:600519.SH", "CN:300750.SZ", "CN:510300.SH",
		"HK:00700.HK", "HK:09988.HK", "HK:03690.HK",
		"US:AAPL.US", "US:NVDA.US", "US:SPY.US",
		"CRYPTO:BTC/USDT", "CRYPTO:ETH/USDT", "CRYPTO:SOL/USDT",
	}
}

type chartCacheEntry struct {
	bars      []market.Bar
	fetchedAt time.Time
}

type chartFetchCall struct {
	done chan struct{}
	bars []market.Bar
	err  error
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
	tushareBaseURL string
	tushareToken   string
	region         string

	mu                 sync.Mutex
	warmedAt           map[string]time.Time
	chartCache         map[string]chartCacheEntry
	chartInFlight      map[string]*chartFetchCall
	tushareStkMinsLast time.Time
	extraSymbolsFn     ExtraSymbolsProvider
}

func NewBarFeeder(gw *Gateway) *BarFeeder {
	return &BarFeeder{
		gw:             gw,
		client:         &http.Client{Timeout: 8 * time.Second},
		okxBaseURL:     defaultOKXCandlesBaseURL,
		binanceBaseURL: defaultBinanceVisionBaseURL,
		yahooBaseURL:   defaultYahooChartBaseURL,
		tencentBaseURL: defaultTencentKLineBaseURL,
		tushareBaseURL: defaultTushareBaseURL,
		warmedAt:       make(map[string]time.Time),
		chartCache:     make(map[string]chartCacheEntry),
		chartInFlight:  make(map[string]*chartFetchCall),
	}
}

// SetTushareToken configures the optional Tushare Pro token for A-share rt_min / stk_mins feeds.
func (f *BarFeeder) SetTushareToken(token string) {
	f.mu.Lock()
	f.tushareToken = strings.TrimSpace(token)
	f.mu.Unlock()
}

func (f *BarFeeder) getTushareToken() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tushareToken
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

// SetRegion configures the deployment region code (e.g. "cn", "us", "jp", "sg", "hk", "eu").
func (f *BarFeeder) SetRegion(region string) {
	f.mu.Lock()
	r := strings.ToLower(strings.TrimSpace(region))
	if r == "" {
		r = "auto"
	}
	f.region = r
	f.mu.Unlock()
}

func (f *BarFeeder) getRegion() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.region == "" {
		return "auto"
	}
	return f.region
}

// SetExtraSymbolsProvider attaches a callback supplying user watchlist symbols for background warming/polling.
func (f *BarFeeder) SetExtraSymbolsProvider(fn ExtraSymbolsProvider) {
	f.mu.Lock()
	f.extraSymbolsFn = fn
	f.mu.Unlock()
}

// ActiveSymbols returns core preset symbols merged with canonicalized user watchlist symbols.
func (f *BarFeeder) ActiveSymbols(ctx context.Context) []string {
	f.mu.Lock()
	fn := f.extraSymbolsFn
	f.mu.Unlock()
	var extra []string
	if fn != nil {
		extra = fn(ctx)
	}
	return MergeSymbolUniverse(extra)
}

func isExternalSidecarSource(src string) bool {
	switch strings.ToLower(strings.TrimSpace(src)) {
	case "futu", "akshare", "baostock", "baostock_5m", "edge-collector", "edge-tushare", "edge-tencent":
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

func tfDurationMS(tf string) int64 {
	switch strings.ToLower(strings.TrimSpace(tf)) {
	case "5m":
		return 5 * 60_000
	case "30m":
		return 30 * 60_000
	case "1d":
		return 24 * 60 * 60_000
	default:
		return 60_000
	}
}

func chartCacheTTL(tf string) time.Duration {
	switch strings.ToLower(strings.TrimSpace(tf)) {
	case "5m":
		return 2 * time.Minute
	case "30m":
		return 5 * time.Minute
	case "1d":
		return 15 * time.Minute
	default:
		return 30 * time.Second
	}
}

// ParseOKXCandles parses OKX V5 /api/v5/market/candles rows into ascending unadjusted 1m bars.
func ParseOKXCandles(canonSym string, body []byte) ([]market.Bar, error) {
	return parseOKXCandlesTF(canonSym, "1m", body)
}

func parseOKXCandlesTF(canonSym, tf string, body []byte) ([]market.Bar, error) {
	durMS := tfDurationMS(tf)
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
			Timeframe:   tf,
			CloseTimeMS: openMS + durMS,
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      math.Max(0, v),
			Turnover:    math.Max(0, turnover),
			Adjusted:    false,
			Source:      "okx_" + tf,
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
	return parseBinanceKlinesTF(canonSym, "1m", body, nowMS)
}

func parseBinanceKlinesTF(canonSym, tf string, body []byte, nowMS int64) ([]market.Bar, error) {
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
		// Align Binance's inclusive closeMS (...999) to canonical bucket close (...000) to match Synthesize.
		if closeMS%1000 == 999 {
			closeMS++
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
			Timeframe:   tf,
			CloseTimeMS: closeMS,
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      math.Max(0, v),
			Turnover:    math.Max(0, turnover),
			Adjusted:    false,
			Source:      "binance_" + tf,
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
	return parseYahooChartTF(canonSym, "1m", body)
}

func parseYahooChartTF(canonSym, tf string, body []byte) ([]market.Bar, error) {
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
		// Yahoo returns bar open timestamp; shift intraday timeframes to bucket close to match Synthesize.
		closeMS := ts * 1000
		if tf != "1d" {
			closeMS += tfDurationMS(tf)
		}
		b := market.Bar{
			Symbol:      canonSym,
			Timeframe:   tf,
			CloseTimeMS: closeMS,
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      vol,
			Adjusted:    false,
			Source:      "yahoo_" + tf,
		}
		if b.Valid() == nil {
			bars = append(bars, b)
		}
	}
	sortBarsAsc(bars)
	return bars, nil
}

func parseTencentMklineTF(canonSym, txKey, tf string, body []byte) ([]market.Bar, error) {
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
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(rawSym, &obj); err != nil {
		return nil, err
	}
	key := "m1"
	switch tf {
	case "5m":
		key = "m5"
	case "30m":
		key = "m30"
	}
	rawRows, ok := obj[key]
	if !ok {
		return nil, fmt.Errorf("tencent mkline missing %s for %s", key, txKey)
	}
	var rows [][]json.RawMessage
	if err := json.Unmarshal(rawRows, &rows); err != nil {
		return nil, err
	}
	bars := make([]market.Bar, 0, len(rows))
	for _, r := range rows {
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
		o := parseJSONFloat(r[1])
		c := parseJSONFloat(r[2])
		h := parseJSONFloat(r[3])
		l := parseJSONFloat(r[4])
		v := parseJSONFloat(r[5]) * 100.0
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
			Timeframe:   tf,
			CloseTimeMS: dt.UTC().UnixMilli(),
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      math.Max(0, v),
			Adjusted:    false,
			Source:      "tencent_" + tf,
		}
		if b.Valid() == nil {
			bars = append(bars, b)
		}
	}
	sortBarsAsc(bars)
	return bars, nil
}

// ParseTencentDaily parses unadjusted Tencent day kline rows ([YYYY-MM-DD, open, close, high, low, volume_lots]).
func ParseTencentDaily(canonSym, txKey string, body []byte) ([]market.Bar, error) {
	var payload struct {
		Code int                        `json:"code"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	rawSym, ok := payload.Data[txKey]
	if !ok {
		return nil, fmt.Errorf("tencent day kline missing key %s", txKey)
	}
	var obj struct {
		Day [][]json.RawMessage `json:"day"`
	}
	if err := json.Unmarshal(rawSym, &obj); err != nil {
		return nil, err
	}
	bars := make([]market.Bar, 0, len(obj.Day))
	for _, r := range obj.Day {
		if len(r) < 6 {
			continue
		}
		var dayStr string
		if err := json.Unmarshal(r[0], &dayStr); err != nil || len(dayStr) < 10 {
			continue
		}
		dt, err := time.ParseInLocation("2006-01-02 15:04", dayStr[:10]+" 15:00", shanghaiTZ)
		if err != nil {
			continue
		}
		o := parseJSONFloat(r[1])
		c := parseJSONFloat(r[2])
		h := parseJSONFloat(r[3])
		l := parseJSONFloat(r[4])
		v := parseJSONFloat(r[5]) * 100.0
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
			Timeframe:   "1d",
			CloseTimeMS: dt.UTC().UnixMilli(),
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      math.Max(0, v),
			Adjusted:    false,
			Source:      "tencent_1d",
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
	return parseTencentMklineTF(canonSym, txKey, "1m", body)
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

// ParseTushareMinBars parses Tushare Pro rt_min / stk_mins JSON responses into ascending unadjusted 1m bars.
func ParseTushareMinBars(canonSym string, body []byte, source string) ([]market.Bar, error) {
	var payload struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			Fields []string `json:"fields"`
			Items  [][]any  `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Code != 0 {
		return nil, fmt.Errorf("tushare code=%d msg=%s", payload.Code, payload.Msg)
	}
	col := make(map[string]int, len(payload.Data.Fields))
	for i, name := range payload.Data.Fields {
		col[strings.ToLower(strings.TrimSpace(name))] = i
	}
	timeIdx, ok := col["time"]
	if !ok {
		timeIdx, ok = col["trade_time"]
	}
	if !ok {
		return nil, fmt.Errorf("tushare response missing time/trade_time field")
	}
	getFloat := func(row []any, key string) float64 {
		idx, exists := col[key]
		if !exists || idx >= len(row) || row[idx] == nil {
			return 0
		}
		switch v := row[idx].(type) {
		case float64:
			return v
		case string:
			fv, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
			return fv
		default:
			return 0
		}
	}
	getStr := func(row []any, idx int) string {
		if idx < 0 || idx >= len(row) || row[idx] == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprintf("%v", row[idx]))
	}

	bars := make([]market.Bar, 0, len(payload.Data.Items))
	for _, row := range payload.Data.Items {
		tsRaw := getStr(row, timeIdx)
		var dt time.Time
		var err error
		if len(tsRaw) >= 19 {
			dt, err = time.ParseInLocation("2006-01-02 15:04:05", tsRaw[:19], shanghaiTZ)
		} else if len(tsRaw) >= 16 {
			dt, err = time.ParseInLocation("2006-01-02 15:04", tsRaw[:16], shanghaiTZ)
		} else {
			continue
		}
		if err != nil {
			continue
		}
		o := getFloat(row, "open")
		h := getFloat(row, "high")
		l := getFloat(row, "low")
		c := getFloat(row, "close")
		v := getFloat(row, "vol")
		amt := getFloat(row, "amount")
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
			Turnover:    math.Max(0, amt),
			Adjusted:    false,
			Source:      source,
		}
		if b.Valid() == nil {
			bars = append(bars, b)
		}
	}
	sortBarsAsc(bars)
	return bars, nil
}

func (f *BarFeeder) doTushareQuery(ctx context.Context, apiName string, params map[string]any) ([]byte, error) {
	tok := f.getTushareToken()
	if tok == "" {
		return nil, fmt.Errorf("tushare token not configured")
	}
	payload, err := json.Marshal(map[string]any{
		"api_name": apiName,
		"token":    tok,
		"params":   params,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.tushareBaseURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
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
		return nil, fmt.Errorf("tushare %s HTTP %d", apiName, resp.StatusCode)
	}
	return body, nil
}

// FetchTushareRTMin fetches the latest authoritative A-share 1m bar via Tushare Pro rt_min.
func (f *BarFeeder) FetchTushareRTMin(ctx context.Context, canonSym string) ([]market.Bar, error) {
	canon, mkt, code, err := market.NormalizeSymbol(canonSym)
	if err != nil {
		return nil, err
	}
	if mkt != market.MarketCN {
		return nil, fmt.Errorf("tushare rt_min supports CN symbols only: %s", canon)
	}
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	body, err := f.doTushareQuery(cctx, "rt_min", map[string]any{
		"ts_code": code,
		"freq":    "1MIN",
	})
	if err != nil {
		return nil, err
	}
	return ParseTushareMinBars(canon, body, "tushare_rt_min")
}

// FetchTushareStkMins fetches historical A-share 1m bars via Tushare Pro stk_mins
// guarded by a 65s cooldown to respect the 1-request/minute account quota.
func (f *BarFeeder) FetchTushareStkMins(ctx context.Context, canonSym string, limit int) ([]market.Bar, error) {
	canon, mkt, code, err := market.NormalizeSymbol(canonSym)
	if err != nil {
		return nil, err
	}
	if mkt != market.MarketCN {
		return nil, fmt.Errorf("tushare stk_mins supports CN symbols only: %s", canon)
	}
	if limit <= 0 || limit > 2400 {
		limit = 240
	}
	now := time.Now()
	f.mu.Lock()
	if !f.tushareStkMinsLast.IsZero() && now.Sub(f.tushareStkMinsLast) < feederTushareStkMinsCooldown {
		f.mu.Unlock()
		return nil, fmt.Errorf("tushare stk_mins cooldown active (1 call/min limit)")
	}
	f.tushareStkMinsLast = now
	f.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := f.doTushareQuery(cctx, "stk_mins", map[string]any{
		"ts_code": code,
		"freq":    "1min",
		"limit":   limit,
	})
	if err != nil {
		return nil, err
	}
	return ParseTushareMinBars(canon, body, "tushare_stk_mins")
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
		} else if perr != nil {
			diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "feeder", Code: "FEEDER_SOURCE_FAIL", Symbol: canonSym, Detail: fmt.Sprintf("okx parse failed: %v; fallback binance", perr)})
		}
	} else {
		diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "feeder", Code: "FEEDER_SOURCE_FAIL", Symbol: canonSym, Detail: fmt.Sprintf("okx fetch failed: %v; fallback binance", err)})
	}
	bnPair := parts[0] + parts[1]
	bnURL := fmt.Sprintf("%s/api/v3/klines?symbol=%s&interval=1m&limit=%d", f.binanceBaseURL, url.QueryEscape(bnPair), limit)
	body, err := f.doGET(ctx, bnURL)
	if err != nil {
		diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "feeder", Code: "FEEDER_SOURCE_FAIL", Symbol: canonSym, Detail: fmt.Sprintf("binance fetch failed: %v", err)})
		return nil, false, err
	}
	bars, err := ParseBinanceKlines(canonSym, body, time.Now().UnixMilli())
	if err != nil {
		return nil, false, err
	}
	return bars, len(bars) > 0, nil
}

// FetchStockBars fetches unadjusted 1m bars using region-aware source priority:
// - region=cn: Tencent/Tushare domestic first, Yahoo fallback for A-shares.
// - region=us/jp/auto: Yahoo Finance first, Tencent/Tushare fallback + rt_min overlay for A-shares.
func (f *BarFeeder) FetchStockBars(ctx context.Context, canonSym string) ([]market.Bar, error) {
	canon, mkt, code, err := market.NormalizeSymbol(canonSym)
	if err != nil {
		return nil, err
	}
	fetchYahoo := func() ([]market.Bar, error) {
		ticker := ToYahooTicker(canon)
		yfURL := fmt.Sprintf("%s/v8/finance/chart/%s?interval=1m&range=5d", f.yahooBaseURL, url.QueryEscape(ticker))
		body, yErr := f.doGET(ctx, yfURL)
		if yErr != nil {
			return nil, yErr
		}
		return ParseYahooChart(canon, body)
	}
	fetchTencent := func() ([]market.Bar, error) {
		txPrefix := "sz"
		if strings.HasSuffix(code, ".SH") {
			txPrefix = "sh"
		}
		digits := strings.SplitN(code, ".", 2)[0]
		txKey := txPrefix + digits
		txURL := fmt.Sprintf("%s/appstock/app/kline/mkline?param=%s,m1,,240", f.tencentBaseURL, txKey)
		tBody, tErr := f.doGET(ctx, txURL)
		if tErr != nil {
			return nil, tErr
		}
		return ParseTencentM1(canon, txKey, tBody)
	}

	var bars []market.Bar
	var primaryErr error
	if mkt == market.MarketCN && f.getRegion() == "cn" {
		if parsed, terr := fetchTencent(); terr == nil && len(parsed) > 0 {
			bars = parsed
		} else {
			primaryErr = terr
		}
		if len(bars) == 0 && f.getTushareToken() != "" {
			if parsed, terr := f.FetchTushareStkMins(ctx, canon, 240); terr == nil && len(parsed) > 0 {
				bars = parsed
			}
		}
		if len(bars) == 0 {
			if parsed, yerr := fetchYahoo(); yerr == nil && len(parsed) > 0 {
				bars = parsed
			} else if primaryErr == nil {
				primaryErr = yerr
			}
		}
	} else {
		if parsed, yerr := fetchYahoo(); yerr == nil && len(parsed) > 0 {
			bars = parsed
		} else {
			primaryErr = yerr
		}
		if len(bars) == 0 && mkt == market.MarketCN {
			if parsed, terr := fetchTencent(); terr == nil && len(parsed) > 0 {
				bars = parsed
			}
		}
		if len(bars) == 0 && mkt == market.MarketCN && f.getTushareToken() != "" {
			if parsed, terr := f.FetchTushareStkMins(ctx, canon, 240); terr == nil && len(parsed) > 0 {
				bars = parsed
			}
		}
	}

	// Overlay authoritative Tushare rt_min latest 1m candle for CN with a short 6s budget.
	if mkt == market.MarketCN && f.getTushareToken() != "" {
		rctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		rtBars, terr := f.FetchTushareRTMin(rctx, canon)
		cancel()
		if terr == nil && len(rtBars) > 0 {
			bars = mergeBarsByCloseTime(bars, rtBars)
		}
	}
	if len(bars) > 0 {
		if primaryErr != nil {
			diag.Record(diag.Entry{
				Level:  diag.LevelWarn,
				Source: diag.SourceServer,
				Module: "feeder",
				Code:   "FEEDER_SOURCE_FAIL",
				Symbol: canon,
				Detail: fmt.Sprintf("primary stock source failed (served by fallback): %v", primaryErr),
			})
		}
		return bars, nil
	}
	if primaryErr != nil {
		diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "feeder", Code: "FEEDER_SOURCE_FAIL", Symbol: canon, Detail: fmt.Sprintf("stock bars fetch failed: %v", primaryErr)})
		return nil, primaryErr
	}
	diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "feeder", Code: "FEEDER_SOURCE_FAIL", Symbol: canon, Detail: fmt.Sprintf("no stock bars returned for %s", canon)})
	return nil, fmt.Errorf("no bars returned for %s", canon)
}

func mergeBarsByCloseTime(base, overlay []market.Bar) []market.Bar {
	if len(overlay) == 0 {
		return base
	}
	m := make(map[int64]market.Bar, len(base)+len(overlay))
	for _, b := range base {
		m[b.CloseTimeMS] = b
	}
	for _, b := range overlay {
		m[b.CloseTimeMS] = b
	}
	out := make([]market.Bar, 0, len(m))
	for _, b := range m {
		out = append(out, b)
	}
	sortBarsAsc(out)
	return out
}

func mergeActiveBar(hist, live market.Bar) market.Bar {
	out := hist
	if live.High > out.High {
		out.High = live.High
	}
	if live.Low > 0 && (out.Low <= 0 || live.Low < out.Low) {
		out.Low = live.Low
	}
	if live.Close > 0 {
		out.Close = live.Close
	}
	if live.Volume > out.Volume {
		out.Volume = live.Volume
	}
	if live.Turnover > out.Turnover {
		out.Turnover = live.Turnover
	}
	if live.CloseTimeMS > out.CloseTimeMS {
		out.CloseTimeMS = live.CloseTimeMS
	}
	return out
}

// mergeChartBars overlays live Synthesize bars onto historical bars without duplicating
// mismatched upstream timestamps or clobbering complete historical bars after restarts.
func mergeChartBars(mkt market.Market, tf string, cal *market.Calendar, hist, live []market.Bar) []market.Bar {
	if len(live) == 0 {
		return hist
	}
	if len(hist) == 0 {
		return live
	}
	if cal == nil {
		cal = market.NewCalendar()
	}
	if tf == "1d" {
		byDay := make(map[string]market.Bar, len(hist)+len(live))
		lastHistDay := cal.TradingDayKey(mkt, time.UnixMilli(hist[len(hist)-1].CloseTimeMS).UTC())
		for _, b := range hist {
			dk := cal.TradingDayKey(mkt, time.UnixMilli(b.CloseTimeMS).UTC())
			byDay[dk] = b
		}
		for _, b := range live {
			dk := cal.TradingDayKey(mkt, time.UnixMilli(b.CloseTimeMS).UTC())
			if existing, ok := byDay[dk]; ok {
				if dk >= lastHistDay {
					byDay[dk] = mergeActiveBar(existing, b)
				}
			} else if dk > lastHistDay {
				byDay[dk] = b
			}
		}
		out := make([]market.Bar, 0, len(byDay))
		for _, b := range byDay {
			out = append(out, b)
		}
		sortBarsAsc(out)
		return out
	}

	lastHistMS := hist[len(hist)-1].CloseTimeMS
	byTS := make(map[int64]market.Bar, len(hist)+len(live))
	for _, b := range hist {
		byTS[b.CloseTimeMS] = b
	}
	for _, b := range live {
		if existing, ok := byTS[b.CloseTimeMS]; ok {
			if b.CloseTimeMS == lastHistMS {
				byTS[b.CloseTimeMS] = mergeActiveBar(existing, b)
			}
		} else if b.CloseTimeMS > lastHistMS {
			byTS[b.CloseTimeMS] = b
		}
	}
	out := make([]market.Bar, 0, len(byTS))
	for _, b := range byTS {
		out = append(out, b)
	}
	sortBarsAsc(out)
	return out
}

func tencentChartKey(code string) string {
	txPrefix := "sz"
	if strings.HasSuffix(code, ".SH") {
		txPrefix = "sh"
	} else if strings.HasSuffix(code, ".BJ") {
		txPrefix = "bj"
	}
	digits := strings.SplitN(code, ".", 2)[0]
	return txPrefix + digits
}

// FetchYahooChartBars fetches multi-timeframe unadjusted bars (e.g. 5m/1mo, 30m/1mo, 1d/3mo) from Yahoo Finance.
func (f *BarFeeder) FetchYahooChartBars(ctx context.Context, canonSym, tf string) ([]market.Bar, error) {
	ticker := ToYahooTicker(canonSym)
	rng := "1mo"
	interval := tf
	switch tf {
	case "5m", "30m":
		rng = "1mo"
	case "1d":
		rng = "3mo"
	default:
		interval = "1m"
		rng = "5d"
	}
	yfURL := fmt.Sprintf("%s/v8/finance/chart/%s?interval=%s&range=%s",
		f.yahooBaseURL, url.QueryEscape(ticker), url.QueryEscape(interval), url.QueryEscape(rng))
	body, err := f.doGET(ctx, yfURL)
	if err != nil {
		return nil, err
	}
	return parseYahooChartTF(canonSym, interval, body)
}

// FetchTencentChartBars fetches unadjusted A-share 5m/30m (~40 trading days) or 1d (90 trading days) bars.
func (f *BarFeeder) FetchTencentChartBars(ctx context.Context, canonSym, tf string) ([]market.Bar, error) {
	canon, _, code, err := market.NormalizeSymbol(canonSym)
	if err != nil {
		return nil, err
	}
	txKey := tencentChartKey(code)
	if tf == "1d" {
		txURL := fmt.Sprintf("%s/appstock/app/fqkline/get?param=%s,day,,,90,", f.tencentBaseURL, txKey)
		body, gerr := f.doGET(ctx, txURL)
		if gerr != nil {
			return nil, gerr
		}
		return ParseTencentDaily(canon, txKey, body)
	}
	normTF := "m5"
	parsedTF := "5m"
	if tf == "30m" {
		normTF = "m30"
		parsedTF = "30m"
	}
	txURL := fmt.Sprintf("%s/appstock/app/kline/mkline?param=%s,%s,,320", f.tencentBaseURL, txKey, normTF)
	body, gerr := f.doGET(ctx, txURL)
	if gerr != nil {
		return nil, gerr
	}
	return parseTencentMklineTF(canon, txKey, parsedTF, body)
}

// FetchCryptoChartBars fetches extended 5m / 30m (~33 days via 2 pages) / 1d (90 days) crypto history.
func (f *BarFeeder) FetchCryptoChartBars(ctx context.Context, canonSym, tf string) ([]market.Bar, error) {
	canon, _, code, err := market.NormalizeSymbol(canonSym)
	if err != nil {
		return nil, err
	}
	parts := strings.SplitN(code, "/", 2)
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid crypto pair %s", code)
	}
	nowMS := time.Now().UnixMilli()
	bnPair := parts[0] + parts[1]
	bnInterval := tf
	bnLimit := 1000
	if tf == "1d" {
		bnLimit = 90
	}
	bnURL := fmt.Sprintf("%s/api/v3/klines?symbol=%s&interval=%s&limit=%d",
		f.binanceBaseURL, url.QueryEscape(bnPair), url.QueryEscape(bnInterval), bnLimit)
	if body, berr := f.doGET(ctx, bnURL); berr == nil {
		if bars, perr := parseBinanceKlinesTF(canon, tf, body, nowMS); perr == nil && len(bars) > 0 {
			if tf == "30m" && len(bars) >= 900 {
				// Fetch one extra page backwards so 30m covers >30 days (1000 * 30m ≈ 20.8d).
				endMS := bars[0].CloseTimeMS - tfDurationMS("30m") - 1
				page2URL := fmt.Sprintf("%s/api/v3/klines?symbol=%s&interval=30m&endTime=%d&limit=600",
					f.binanceBaseURL, url.QueryEscape(bnPair), endMS)
				if b2, err2 := f.doGET(ctx, page2URL); err2 == nil {
					if bars2, p2 := parseBinanceKlinesTF(canon, tf, b2, nowMS); p2 == nil && len(bars2) > 0 {
						bars = mergeBarsByCloseTime(bars2, bars)
					}
				}
			}
			return bars, nil
		}
	}

	okxInst := parts[0] + "-" + parts[1]
	okxBar := tf
	okxLimit := 300
	if tf == "1d" {
		okxBar = "1Dutc"
		okxLimit = 90
	}
	okxURL := fmt.Sprintf("%s/api/v5/market/candles?instId=%s&bar=%s&limit=%d",
		f.okxBaseURL, url.QueryEscape(okxInst), url.QueryEscape(okxBar), okxLimit)
	body, err := f.doGET(ctx, okxURL)
	if err != nil {
		return nil, err
	}
	return parseOKXCandlesTF(canon, tf, body)
}

func (f *BarFeeder) putChartCacheLocked(key string, entry chartCacheEntry, now time.Time) {
	if f.chartCache == nil {
		f.chartCache = make(map[string]chartCacheEntry)
	}
	if len(f.chartCache) >= maxChartCacheEntries {
		for k, v := range f.chartCache {
			parts := strings.SplitN(k, "|", 2)
			tf := "5m"
			if len(parts) == 2 {
				tf = parts[1]
			}
			if now.Sub(v.fetchedAt) >= chartCacheTTL(tf) {
				delete(f.chartCache, k)
			}
		}
		for len(f.chartCache) >= maxChartCacheEntries {
			var oldestKey string
			var oldestAt time.Time
			for k, v := range f.chartCache {
				if oldestKey == "" || v.fetchedAt.Before(oldestAt) {
					oldestKey = k
					oldestAt = v.fetchedAt
				}
			}
			if oldestKey == "" {
				break
			}
			delete(f.chartCache, oldestKey)
		}
	}
	f.chartCache[key] = entry
}

// GetChartBars returns cached near-1-month (3mo for 1d) chart bars merged with live in-memory tail bars.
func (f *BarFeeder) GetChartBars(ctx context.Context, symbol, timeframe string, limit int) ([]market.Bar, error) {
	if f.gw == nil || f.gw.bars == nil {
		return nil, fmt.Errorf("bar store unavailable")
	}
	canon, mkt, _, err := market.NormalizeSymbol(symbol)
	if err != nil {
		return nil, err
	}
	tf := strings.ToLower(strings.TrimSpace(timeframe))
	if tf == "" {
		tf = "1m"
	}
	if tf == "1m" {
		bars, serr := f.gw.bars.Synthesize(canon, "1m")
		if serr != nil {
			return nil, serr
		}
		if limit > 0 && len(bars) > limit {
			bars = bars[len(bars)-limit:]
		}
		return bars, nil
	}
	if tf != "5m" && tf != "30m" && tf != "1d" {
		return nil, fmt.Errorf("unsupported timeframe %q (want 1m|5m|30m|1d)", timeframe)
	}

	cacheKey := canon + "|" + tf
	ttl := chartCacheTTL(tf)
	now := time.Now()
	var (
		hist []market.Bar
		call *chartFetchCall
	)
	f.mu.Lock()
	if f.chartCache == nil {
		f.chartCache = make(map[string]chartCacheEntry)
	}
	if f.chartInFlight == nil {
		f.chartInFlight = make(map[string]*chartFetchCall)
	}
	entry, hasCache := f.chartCache[cacheKey]
	if hasCache && now.Sub(entry.fetchedAt) < ttl && len(entry.bars) > 0 {
		hist = entry.bars
		f.mu.Unlock()
	} else if existing, ok := f.chartInFlight[cacheKey]; ok {
		f.mu.Unlock()
		select {
		case <-existing.done:
			if existing.err == nil && len(existing.bars) > 0 {
				hist = existing.bars
			} else if hasCache && len(entry.bars) > 0 {
				hist = entry.bars
			}
		case <-ctx.Done():
			if hasCache && len(entry.bars) > 0 {
				hist = entry.bars
			}
		}
	} else {
		call = &chartFetchCall{done: make(chan struct{})}
		f.chartInFlight[cacheKey] = call
		f.mu.Unlock()

		fctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		var fetched []market.Bar
		var ferr error
		switch mkt {
		case market.MarketCrypto:
			fetched, ferr = f.FetchCryptoChartBars(fctx, canon, tf)
		case market.MarketCN:
			if f.getRegion() == "cn" {
				fetched, ferr = f.FetchTencentChartBars(fctx, canon, tf)
				if ferr != nil || len(fetched) == 0 {
					fetched, ferr = f.FetchYahooChartBars(fctx, canon, tf)
				}
			} else {
				fetched, ferr = f.FetchYahooChartBars(fctx, canon, tf)
				if ferr != nil || len(fetched) == 0 {
					fetched, ferr = f.FetchTencentChartBars(fctx, canon, tf)
				}
			}
		default:
			fetched, ferr = f.FetchYahooChartBars(fctx, canon, tf)
		}
		cancel()

		call.bars = fetched
		call.err = ferr
		f.mu.Lock()
		if ferr == nil && len(fetched) > 0 {
			hist = fetched
			f.putChartCacheLocked(cacheKey, chartCacheEntry{bars: fetched, fetchedAt: now}, now)
		} else if hasCache && len(entry.bars) > 0 {
			hist = entry.bars
		}
		delete(f.chartInFlight, cacheKey)
		close(call.done)
		f.mu.Unlock()
	}

	live, serr := f.gw.bars.Synthesize(canon, tf)
	if serr != nil && len(hist) == 0 {
		return nil, serr
	}
	merged := mergeChartBars(mkt, tf, f.gw.cal, hist, live)
	if limit > 0 && len(merged) > limit {
		merged = merged[len(merged)-limit:]
	}
	return merged, nil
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

// WarmAll concurrently warms core preset and user watchlist symbols across all four markets (bounded at 4 workers).
func (f *BarFeeder) WarmAll(ctx context.Context) map[string]int {
	symbols := f.ActiveSymbols(ctx)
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
	for _, sym := range f.ActiveSymbols(ctx) {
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
	for _, sym := range f.ActiveSymbols(ctx) {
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
		if mkt == market.MarketCN && f.getRegion() == "cn" && f.getTushareToken() != "" {
			rctx, rcancel := context.WithTimeout(ctx, 6*time.Second)
			rtBars, rerr := f.FetchTushareRTMin(rctx, canon)
			rcancel()
			if rerr == nil && len(rtBars) > 0 {
				f.ingestBars(canon, mkt, rtBars, true)
				continue
			}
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
		total := len(f.ActiveSymbols(ctx))
		res := f.WarmAll(ctx)
		log.Printf("[bar-feeder] initial warmup finished (%d/%d symbols loaded)", len(res), total)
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
