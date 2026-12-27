package quant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	defaultCryptoFngURL        = "https://api.alternative.me/fng/?limit=10&format=json"
	cryptoWeatherBarCacheTTL   = 15 * time.Minute
	cryptoWeatherFngCacheTTL   = 1 * time.Hour
	cryptoWeatherNewsLookback  = 12 * time.Hour
	cryptoWeatherMinBars       = 60
	cryptoWeatherMaxSymbols    = 10
	cryptoWeatherBucket4HMS    = int64(4 * 3600 * 1000)
	cryptoWeatherHMMVarFloor   = 0.05
	cryptoWeatherHMMAlpha      = 1e-3
	cryptoWeatherHMMMaxIter    = 25
	cryptoWeatherHMMTol        = 1e-4
	cryptoWeatherFilterTemp    = 2.0
	cryptoWeatherNegInf        = -1e300
	cryptoWeatherLog2Pi        = 1.8378770664093453 // math.Log(2 * math.Pi)
	weatherStateTrendUp        = 0
	weatherStateChopRange      = 1
	weatherStateHighRisk       = 2
	weatherCodeTrendUp         = "TREND_UP"
	weatherCodeChopRange       = "CHOP_RANGE"
	weatherCodeHighRisk        = "HIGH_RISK"
	weatherCodeWarmingUp       = "WARMING_UP"
	weatherLabelTrendUp        = "平稳上涨"
	weatherLabelChopRange      = "横盘震荡"
	weatherLabelHighRisk       = "高波动风险"
	weatherLabelWarmingUp      = "数据准备中"
)

// CryptoWeatherSnapshot bundles the live crypto Fear & Greed index and per-coin 4H regime assessments.
type CryptoWeatherSnapshot struct {
	UpdatedAt     int64               `json:"updated_at"`
	FngAvailable  bool                `json:"fng_available"`
	FngValue      int                 `json:"fng_value"`
	FngLabel      string              `json:"fng_label"`
	FngChange5D   int                 `json:"fng_change_5d"`
	FngStatusNote string              `json:"fng_status_note"`
	Items         []CryptoWeatherItem `json:"items"`
}

// CryptoWeatherItem represents the 4H market state and plain-Chinese action guidance for one crypto pair.
type CryptoWeatherItem struct {
	Symbol          string  `json:"symbol"`
	DisplayName     string  `json:"display_name"`
	Price           float64 `json:"price"`
	Change4HPct     float64 `json:"change_4h_pct"`
	State           string  `json:"state"`
	StateLabel      string  `json:"state_label"`
	StateProbPct    float64 `json:"state_prob_pct"`
	NextRiskProbPct float64 `json:"next_risk_prob_pct"`
	BuyAllowed      bool    `json:"buy_allowed"`
	ActionTip       string  `json:"action_tip"`
	NewsWarning     string  `json:"news_warning,omitempty"`
	BarCloseTimeMS  int64   `json:"bar_close_time_ms"`
	Source          string  `json:"source"`
}

// Bar4H represents one closed 4-hour candle used by the asymmetric downside-risk regime model.
type Bar4H struct {
	OpenTimeMS  int64
	CloseTimeMS int64
	Open        float64
	High        float64
	Low         float64
	Close       float64
	Volume      float64
	TakerBuyVol float64
}

// WeatherNewsItem carries minimal event metadata for coin-specific severe negative news screening.
type WeatherNewsItem struct {
	Title       string
	Summary     string
	Score       int
	PublishedAt int64
	CreatedAt   int64
}

// WeatherNewsProvider supplies recent intelligence events for coin-specific risk screening.
type WeatherNewsProvider func(ctx context.Context) []WeatherNewsItem

type weatherBarCacheEntry struct {
	bars      []Bar4H
	source    string
	fetchedAt time.Time
}

type weatherFngCache struct {
	available bool
	value     int
	label     string
	change5D  int
	note      string
	fetchedAt time.Time
}

// CryptoWeatherService computes cached 4H crypto regime weatherglass snapshots with Fear & Greed
// and coin-specific negative news protection.
type CryptoWeatherService struct {
	extraSymbolsFn ExtraSymbolsProvider
	newsFn         WeatherNewsProvider

	mu         sync.RWMutex
	httpClient *http.Client
	binanceURL string
	okxURL     string
	fngURL     string
	nowFn      func() time.Time
	barCache   map[string]weatherBarCacheEntry
	fngCache   weatherFngCache
	lastSnap   CryptoWeatherSnapshot
	hasSnap    bool
	refreshing bool
}

// NewCryptoWeatherService constructs a CryptoWeatherService using Binance Vision with OKX fallback.
func NewCryptoWeatherService(extraSymbols ExtraSymbolsProvider, newsFn WeatherNewsProvider) *CryptoWeatherService {
	return &CryptoWeatherService{
		extraSymbolsFn: extraSymbols,
		newsFn:         newsFn,
		httpClient: &http.Client{
			Timeout: 6 * time.Second,
		},
		binanceURL: defaultBinanceVisionBaseURL,
		okxURL:     defaultOKXCandlesBaseURL,
		fngURL:     defaultCryptoFngURL,
		nowFn:      time.Now,
		barCache:   make(map[string]weatherBarCacheEntry),
	}
}

func (s *CryptoWeatherService) SetHTTPClient(c *http.Client) {
	if c == nil {
		return
	}
	s.mu.Lock()
	s.httpClient = c
	s.mu.Unlock()
}

func (s *CryptoWeatherService) SetEndpoints(binanceURL, okxURL, fngURL string) {
	s.mu.Lock()
	if strings.TrimSpace(binanceURL) != "" {
		s.binanceURL = strings.TrimRight(strings.TrimSpace(binanceURL), "/")
	}
	if strings.TrimSpace(okxURL) != "" {
		s.okxURL = strings.TrimRight(strings.TrimSpace(okxURL), "/")
	}
	if strings.TrimSpace(fngURL) != "" {
		s.fngURL = strings.TrimSpace(fngURL)
	}
	s.mu.Unlock()
}

func (s *CryptoWeatherService) SetClock(fn func() time.Time) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.nowFn = fn
	s.mu.Unlock()
}

func (s *CryptoWeatherService) now() time.Time {
	s.mu.RLock()
	fn := s.nowFn
	s.mu.RUnlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// CachedSnapshot returns the latest cached snapshot without blocking on network IO.
// When empty or stale beyond 15m, it kicks off a single background refresh.
func (s *CryptoWeatherService) CachedSnapshot() (CryptoWeatherSnapshot, bool) {
	now := s.now()
	s.mu.RLock()
	snap := s.lastSnap
	ok := s.hasSnap
	stale := !ok || snap.UpdatedAt <= 0 || now.Sub(time.Unix(snap.UpdatedAt, 0)) > cryptoWeatherBarCacheTTL
	refreshing := s.refreshing
	s.mu.RUnlock()

	if stale && !refreshing {
		s.triggerAsyncRefresh()
	}
	return snap, ok
}

func (s *CryptoWeatherService) triggerAsyncRefresh() {
	s.mu.Lock()
	if s.refreshing {
		s.mu.Unlock()
		return
	}
	s.refreshing = true
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			s.refreshing = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.Snapshot(ctx, false)
	}()
}

func (s *CryptoWeatherService) targetSymbols(ctx context.Context) []string {
	defaults := []string{"CRYPTO:BTC/USDT", "CRYPTO:ETH/USDT", "CRYPTO:SOL/USDT"}
	seen := make(map[string]bool, cryptoWeatherMaxSymbols)
	out := make([]string, 0, cryptoWeatherMaxSymbols)
	add := func(raw string) {
		if len(out) >= cryptoWeatherMaxSymbols {
			return
		}
		canon, mkt, _, err := market.NormalizeSymbol(raw)
		if err != nil || mkt != market.MarketCrypto || seen[canon] {
			return
		}
		seen[canon] = true
		out = append(out, canon)
	}
	for _, sym := range defaults {
		add(sym)
	}
	if s.extraSymbolsFn != nil {
		for _, sym := range s.extraSymbolsFn(ctx) {
			add(sym)
		}
	}
	return out
}

// Snapshot returns the current 4H crypto weatherglass snapshot, refreshing caches when expired or forced.
func (s *CryptoWeatherService) Snapshot(ctx context.Context, forceRefresh bool) CryptoWeatherSnapshot {
	now := s.now()
	fng := s.getFng(ctx, now, forceRefresh)
	var news []WeatherNewsItem
	if s.newsFn != nil {
		news = s.newsFn(ctx)
	}
	symbols := s.targetSymbols(ctx)
	items := make([]CryptoWeatherItem, len(symbols))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, sym := range symbols {
		wg.Add(1)
		go func(idx int, target string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				items[idx] = EvaluateCryptoWeatherItem(target, nil, "", fng.available, fng.value, fng.change5D, "")
				return
			}
			fctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			bars, source := s.getBars4H(fctx, target, now, forceRefresh)
			cancel()
			warning := DetectCoinNegativeWarning(target, news, now.Unix())
			items[idx] = EvaluateCryptoWeatherItem(target, bars, source, fng.available, fng.value, fng.change5D, warning)
		}(i, sym)
	}
	wg.Wait()

	snap := CryptoWeatherSnapshot{
		UpdatedAt:     now.Unix(),
		FngAvailable:  fng.available,
		FngValue:      fng.value,
		FngLabel:      fng.label,
		FngChange5D:   fng.change5D,
		FngStatusNote: fng.note,
		Items:         items,
	}

	s.mu.Lock()
	s.lastSnap = snap
	s.hasSnap = true
	s.mu.Unlock()
	return snap
}

func (s *CryptoWeatherService) doGET(ctx context.Context, rawURL string) ([]byte, error) {
	s.mu.RLock()
	client := s.httpClient
	s.mu.RUnlock()
	if client == nil {
		client = &http.Client{Timeout: 6 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "IntelHub/2.8")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func (s *CryptoWeatherService) getFng(ctx context.Context, now time.Time, force bool) weatherFngCache {
	s.mu.RLock()
	cached := s.fngCache
	fngURL := s.fngURL
	s.mu.RUnlock()

	if !force && cached.available && !cached.fetchedAt.IsZero() && now.Sub(cached.fetchedAt) < cryptoWeatherFngCacheTTL {
		return cached
	}

	body, err := s.doGET(ctx, fngURL)
	if err == nil {
		if parsed, perr := parseCryptoFngResponse(body); perr == nil {
			parsed.fetchedAt = now
			s.mu.Lock()
			s.fngCache = parsed
			s.mu.Unlock()
			return parsed
		} else {
			diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "crypto_weather", Code: "FNG_PARSE_FAIL", Detail: perr.Error()})
		}
	} else {
		diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "crypto_weather", Code: "FNG_FETCH_FAIL", Detail: err.Error()})
	}
	// Graceful degradation: preserve previous reading if available.
	return cached
}

func parseCryptoFngResponse(body []byte) (weatherFngCache, error) {
	var payload struct {
		Data []struct {
			Value     string `json:"value"`
			Timestamp string `json:"timestamp"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return weatherFngCache{}, err
	}
	if len(payload.Data) == 0 {
		return weatherFngCache{}, fmt.Errorf("empty fng data")
	}
	val, err := strconv.Atoi(strings.TrimSpace(payload.Data[0].Value))
	if err != nil {
		return weatherFngCache{}, fmt.Errorf("invalid fng value: %w", err)
	}
	if val < 0 {
		val = 0
	} else if val > 100 {
		val = 100
	}
	d5Idx := 5
	if d5Idx >= len(payload.Data) {
		d5Idx = len(payload.Data) - 1
	}
	prevVal := val
	if p, perr := strconv.Atoi(strings.TrimSpace(payload.Data[d5Idx].Value)); perr == nil {
		prevVal = p
	}
	chg5D := val - prevVal
	label, note := classifyCryptoFng(val, chg5D)
	return weatherFngCache{
		available: true,
		value:     val,
		label:     label,
		change5D:  chg5D,
		note:      note,
	}, nil
}

func classifyCryptoFng(val, chg5D int) (label, note string) {
	switch {
	case val <= 24:
		label = "极度恐慌"
	case val <= 44:
		label = "恐慌"
	case val <= 55:
		label = "中性"
	case val <= 74:
		label = "贪婪"
	default:
		label = "极度贪婪"
	}
	switch {
	case val >= 75:
		note = "情绪过热，建议暂停追高"
	case chg5D <= -18:
		note = "近 5 日情绪急跌，先以防守观察为主"
	case val <= 25:
		note = "市场处于恐慌区间，可留意企稳后的回调机会"
	default:
		note = "情绪处于常态区间"
	}
	return label, note
}

func (s *CryptoWeatherService) getBars4H(ctx context.Context, canonSym string, now time.Time, force bool) ([]Bar4H, string) {
	s.mu.RLock()
	entry, ok := s.barCache[canonSym]
	bnBase := s.binanceURL
	okxBase := s.okxURL
	s.mu.RUnlock()

	if !force && ok && len(entry.bars) > 0 && now.Sub(entry.fetchedAt) < cryptoWeatherBarCacheTTL {
		return entry.bars, entry.source
	}

	rawPair := strings.TrimPrefix(strings.ToUpper(canonSym), "CRYPTO:")
	parts := strings.Split(rawPair, "/")
	if len(parts) != 2 {
		return entry.bars, entry.source
	}
	base, quote := parts[0], parts[1]
	nowMS := now.UnixMilli()

	bnURL := fmt.Sprintf("%s/api/v3/klines?symbol=%s&interval=4h&limit=400", bnBase, url.QueryEscape(base+quote))
	if body, err := s.doGET(ctx, bnURL); err == nil {
		if bars, perr := parseBinance4HBars(body, nowMS); perr == nil && len(bars) > 0 {
			s.mu.Lock()
			s.barCache[canonSym] = weatherBarCacheEntry{bars: bars, source: "binance_4h", fetchedAt: now}
			s.mu.Unlock()
			return bars, "binance_4h"
		}
	}

	okxURL := fmt.Sprintf("%s/api/v5/market/candles?instId=%s&bar=4H&limit=300", okxBase, url.QueryEscape(base+"-"+quote))
	if body, err := s.doGET(ctx, okxURL); err == nil {
		if bars, perr := parseOKX4HBars(body, nowMS); perr == nil && len(bars) > 0 {
			s.mu.Lock()
			s.barCache[canonSym] = weatherBarCacheEntry{bars: bars, source: "okx_4h", fetchedAt: now}
			s.mu.Unlock()
			return bars, "okx_4h"
		}
	}

	return entry.bars, entry.source
}

func parseBinance4HBars(body []byte, nowMS int64) ([]Bar4H, error) {
	var rows [][]json.RawMessage
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	out := make([]Bar4H, 0, len(rows))
	for _, row := range rows {
		if len(row) < 7 {
			continue
		}
		var openMS, closeMS int64
		if err := json.Unmarshal(row[0], &openMS); err != nil {
			continue
		}
		if err := json.Unmarshal(row[6], &closeMS); err != nil {
			closeMS = openMS + cryptoWeatherBucket4HMS - 1
		}
		if nowMS > 0 && closeMS > nowMS {
			continue
		}
		o := parseJSONFloat(row[1])
		h := parseJSONFloat(row[2])
		l := parseJSONFloat(row[3])
		c := parseJSONFloat(row[4])
		v := parseJSONFloat(row[5])
		if o <= 0 || h <= 0 || l <= 0 || c <= 0 {
			continue
		}
		var takerBuy float64
		if len(row) >= 10 {
			takerBuy = parseJSONFloat(row[9])
		}
		out = append(out, Bar4H{
			OpenTimeMS:  openMS,
			CloseTimeMS: closeMS,
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      v,
			TakerBuyVol: takerBuy,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OpenTimeMS < out[j].OpenTimeMS })
	return out, nil
}

func parseOKX4HBars(body []byte, nowMS int64) ([]Bar4H, error) {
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
	out := make([]Bar4H, 0, len(payload.Data))
	for _, row := range payload.Data {
		if len(row) < 6 {
			continue
		}
		openMS, err := strconv.ParseInt(row[0], 10, 64)
		if err != nil {
			continue
		}
		closeMS := openMS + cryptoWeatherBucket4HMS - 1
		if nowMS > 0 && openMS+cryptoWeatherBucket4HMS > nowMS {
			continue
		}
		o, err1 := strconv.ParseFloat(row[1], 64)
		h, err2 := strconv.ParseFloat(row[2], 64)
		l, err3 := strconv.ParseFloat(row[3], 64)
		c, err4 := strconv.ParseFloat(row[4], 64)
		v, _ := strconv.ParseFloat(row[5], 64)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil || c <= 0 {
			continue
		}
		out = append(out, Bar4H{
			OpenTimeMS:  openMS,
			CloseTimeMS: closeMS,
			Open:        o,
			High:        h,
			Low:         l,
			Close:       c,
			Volume:      v,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OpenTimeMS < out[j].OpenTimeMS })
	return out, nil
}

// cryptoCoinDisplay extracts the short display symbol (e.g. BTC) from a canonical ticker.
func cryptoCoinDisplay(canonSym string) string {
	pair := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(canonSym)), "CRYPTO:")
	if idx := strings.Index(pair, "/"); idx > 0 {
		return pair[:idx]
	}
	return pair
}

var cryptoGeneralContextKW = []string{
	"加密", "币圈", "交易所", "稳定币", "USDT", "USDC", "WEB3", "DEFI", "钱包", "链上",
}

var cryptoSevereNegativeKW = []string{
	"黑客", "被盗", "漏洞", "攻击", "爆雷", "破产", "挤兑", "暂停提现", "清退", "起诉", "脱锚", "闪崩", "归零",
	"HACK", "EXPLOIT", "BANKRUPT", "INSOLVEN", "DEPEG",
}

func coinContextKeywords(base string) []string {
	switch strings.ToUpper(base) {
	case "BTC":
		return []string{"BTC", "比特币", "BITCOIN"}
	case "ETH":
		return []string{"ETH", "以太坊", "ETHEREUM"}
	case "SOL":
		return []string{"SOL", "SOLANA"}
	case "BNB":
		return []string{"BNB", "币安币"}
	case "DOGE":
		return []string{"DOGE", "狗狗币"}
	default:
		return []string{strings.ToUpper(base)}
	}
}

func containsAny(haystack string, needles []string) bool {
	for _, kw := range needles {
		if kw != "" && strings.Contains(haystack, kw) {
			return true
		}
	}
	return false
}

// DetectCoinNegativeWarning returns a severe coin- or crypto-specific negative headline from the
// last 12 hours, deliberately ignoring macro/geopolitical news that lacks crypto context.
func DetectCoinNegativeWarning(canonSym string, items []WeatherNewsItem, nowUnix int64) string {
	if len(items) == 0 {
		return ""
	}
	base := cryptoCoinDisplay(canonSym)
	coinKWs := coinContextKeywords(base)
	cutoff := nowUnix - int64(cryptoWeatherNewsLookback.Seconds())

	bestScore := -1
	bestTitle := ""
	for _, it := range items {
		if it.Score < 7 {
			continue
		}
		visibleAt := it.PublishedAt
		if it.CreatedAt > visibleAt {
			visibleAt = it.CreatedAt
		}
		if visibleAt > 0 && visibleAt < cutoff {
			continue
		}
		title := strings.TrimSpace(it.Title)
		blob := strings.ToUpper(title + " " + it.Summary)
		if !containsAny(blob, cryptoSevereNegativeKW) {
			continue
		}
		if !containsAny(blob, coinKWs) && !containsAny(blob, cryptoGeneralContextKW) {
			continue
		}
		if it.Score > bestScore {
			bestScore = it.Score
			bestTitle = title
		}
	}
	return bestTitle
}

// EvaluateCryptoWeatherItem computes the 4H regime probabilities and plain-Chinese action tip.
func EvaluateCryptoWeatherItem(
	canonSym string,
	bars []Bar4H,
	source string,
	fngAvailable bool,
	fngValue int,
	fngChange5D int,
	newsWarning string,
) CryptoWeatherItem {
	item := CryptoWeatherItem{
		Symbol:      canonSym,
		DisplayName: cryptoCoinDisplay(canonSym),
		State:       weatherCodeWarmingUp,
		StateLabel:  weatherLabelWarmingUp,
		NewsWarning: newsWarning,
		Source:      source,
	}
	if len(bars) > 0 {
		last := bars[len(bars)-1]
		item.Price = last.Close
		item.BarCloseTimeMS = last.CloseTimeMS
		if len(bars) >= 2 && bars[len(bars)-2].Close > 0 {
			item.Change4HPct = math.Round(((last.Close/bars[len(bars)-2].Close)-1.0)*10000) / 100
		}
	}
	if len(bars) < cryptoWeatherMinBars {
		if newsWarning != "" {
			item.BuyAllowed = false
			item.ActionTip = "检测到币种负面风险消息，建议暂时观望，暂不新开仓"
		} else {
			item.ActionTip = "正在拉取近期 4 小时历史走势，稍后给出状态判断"
		}
		return item
	}

	rawFeats := extractAsymmetric4HFeatures(bars)
	obs := make([][4]float64, 0, len(rawFeats))
	for _, f := range rawFeats {
		if f.valid {
			obs = append(obs, f.vec)
		}
	}
	if len(obs) < 30 {
		item.ActionTip = "正在准备历史波动样本，稍后给出状态判断"
		return item
	}

	scaler := fitWeatherScaler(obs, 5.0)
	stdObs := scaler.transformAll(obs)
	hmm := fitGaussianHMM3(stdObs)
	post, nextPred := hmm.filterSequence(stdObs, cryptoWeatherFilterTemp)

	topIdx := weatherStateChopRange
	if post[weatherStateTrendUp] >= post[topIdx] {
		topIdx = weatherStateTrendUp
	}
	if post[weatherStateHighRisk] >= post[topIdx] {
		topIdx = weatherStateHighRisk
	}
	switch topIdx {
	case weatherStateTrendUp:
		item.State = weatherCodeTrendUp
		item.StateLabel = weatherLabelTrendUp
	case weatherStateHighRisk:
		item.State = weatherCodeHighRisk
		item.StateLabel = weatherLabelHighRisk
	default:
		item.State = weatherCodeChopRange
		item.StateLabel = weatherLabelChopRange
	}
	item.StateProbPct = math.Round(post[topIdx]*1000) / 10
	item.NextRiskProbPct = math.Round(nextPred[weatherStateHighRisk]*1000) / 10
	item.BuyAllowed, item.ActionTip = buildPlainWeatherTip(item.State, item.NextRiskProbPct, fngAvailable, fngValue, fngChange5D, newsWarning)
	return item
}

func buildPlainWeatherTip(
	state string,
	nextRiskProbPct float64,
	fngAvailable bool,
	fngValue int,
	fngChange5D int,
	newsWarning string,
) (bool, string) {
	if strings.TrimSpace(newsWarning) != "" {
		return false, "检测到币种负面风险消息，建议暂时观望，暂不新开仓"
	}
	if state == weatherCodeHighRisk || nextRiskProbPct >= 45.0 {
		return false, "当前波动风险偏高，暂不建议追买，以防守保护本金为主"
	}
	if fngAvailable && fngValue >= 75 {
		return false, "全网情绪偏热（极度贪婪），暂停追高，避免高位接盘"
	}
	if fngAvailable && fngChange5D <= -18 {
		return false, "近 5 日情绪急剧降温，先观察企稳信号再考虑介入"
	}
	if state == weatherCodeTrendUp {
		if fngAvailable && fngValue <= 25 && nextRiskProbPct < 25.0 {
			return true, "趋势企稳叠加低位恐慌修复，适合逢回踩分批关注"
		}
		return true, "趋势平稳向上，可结合回踩支撑位顺势关注"
	}
	return true, "处于横盘震荡区间，建议轻仓耐心等待回踩机会"
}

type weatherFeatRow struct {
	valid bool
	vec   [4]float64
}

func extractAsymmetric4HFeatures(bars []Bar4H) []weatherFeatRow {
	n := len(bars)
	out := make([]weatherFeatRow, n)
	if n == 0 {
		return out
	}
	closes := make([]float64, n)
	opens := make([]float64, n)
	lows := make([]float64, n)
	for i, b := range bars {
		closes[i] = math.Max(b.Close, 1e-12)
		opens[i] = math.Max(b.Open, 1e-12)
		lows[i] = math.Max(b.Low, 1e-12)
	}
	ema21 := weatherEMA(closes, 21)
	atrs := weatherATR(bars, 14)

	rets := make([]float64, n)
	redStress := make([]float64, n)
	flows := make([]float64, n)
	for i, b := range bars {
		if i > 0 {
			rets[i] = math.Log(closes[i] / closes[i-1])
		}
		bodyDrop := math.Max(0, (opens[i]-closes[i])/opens[i])
		lowerWick := math.Max(0, (math.Min(opens[i], closes[i])-lows[i])/opens[i])
		redStress[i] = bodyDrop + 0.35*lowerWick

		if b.TakerBuyVol > 0 && b.Volume > 1e-12 {
			flows[i] = clampFloat((2.0*b.TakerBuyVol-b.Volume)/b.Volume, -1.0, 1.0)
		} else if b.High > b.Low {
			flows[i] = clampFloat((b.Close-b.Open)/(b.High-b.Low), -1.0, 1.0)
		}
	}

	for i := 20; i < n; i++ {
		var negSqSum float64
		for j := i - 11; j <= i; j++ {
			if rets[j] < 0 {
				negSqSum += rets[j] * rets[j]
			}
		}
		downSemivol := math.Sqrt(negSqSum / 12.0)

		var redSum float64
		for j := i - 5; j <= i; j++ {
			redSum += redStress[j]
		}
		downRisk := 0.5*downSemivol + 0.5*(redSum/6.0)

		var flowSum float64
		for j := i - 2; j <= i; j++ {
			flowSum += flows[j]
		}
		flow4H := flowSum / 3.0

		atrDenom := math.Max(atrs[i], closes[i]*0.002)
		trendZ := clampFloat((closes[i]-ema21[i])/atrDenom, -4.0, 4.0)
		out[i] = weatherFeatRow{
			valid: true,
			vec:   [4]float64{rets[i], downRisk, flow4H, trendZ},
		}
	}
	return out
}

func weatherEMA(vals []float64, period int) []float64 {
	if len(vals) == 0 {
		return nil
	}
	out := make([]float64, len(vals))
	out[0] = vals[0]
	k := 2.0 / float64(period+1)
	for i := 1; i < len(vals); i++ {
		out[i] = vals[i]*k + out[i-1]*(1.0-k)
	}
	return out
}

func weatherATR(bars []Bar4H, period int) []float64 {
	if len(bars) == 0 {
		return nil
	}
	trs := make([]float64, len(bars))
	for i, b := range bars {
		tr := math.Max(b.High-b.Low, 1e-12)
		if i > 0 {
			pc := bars[i-1].Close
			tr = math.Max(tr, math.Max(math.Abs(b.High-pc), math.Abs(b.Low-pc)))
		}
		trs[i] = tr
	}
	return weatherEMA(trs, period)
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func logSumExp3(vals [3]float64) float64 {
	m := vals[0]
	if vals[1] > m {
		m = vals[1]
	}
	if vals[2] > m {
		m = vals[2]
	}
	if m <= cryptoWeatherNegInf*0.5 {
		return cryptoWeatherNegInf
	}
	s := math.Exp(vals[0]-m) + math.Exp(vals[1]-m) + math.Exp(vals[2]-m)
	return m + math.Log(math.Max(s, 1e-300))
}

type weatherScaler struct {
	means [4]float64
	stds  [4]float64
	clip  float64
}

func fitWeatherScaler(rows [][4]float64, clip float64) weatherScaler {
	n := float64(len(rows))
	var sc weatherScaler
	sc.clip = clip
	for _, r := range rows {
		for d := 0; d < 4; d++ {
			sc.means[d] += r[d]
		}
	}
	for d := 0; d < 4; d++ {
		sc.means[d] /= n
	}
	for _, r := range rows {
		for d := 0; d < 4; d++ {
			diff := r[d] - sc.means[d]
			sc.stds[d] += diff * diff
		}
	}
	for d := 0; d < 4; d++ {
		sc.stds[d] = math.Max(math.Sqrt(math.Max(sc.stds[d]/n, 1e-12)), 1e-9)
	}
	return sc
}

func (sc weatherScaler) transformAll(rows [][4]float64) [][4]float64 {
	out := make([][4]float64, len(rows))
	for i, r := range rows {
		for d := 0; d < 4; d++ {
			out[i][d] = clampFloat((r[d]-sc.means[d])/sc.stds[d], -sc.clip, sc.clip)
		}
	}
	return out
}

type gaussianHMM3 struct {
	pi       [3]float64
	trans    [3][3]float64
	means    [3][4]float64
	vars     [3][4]float64
	logPi    [3]float64
	logTrans [3][3]float64
	logConst [3]float64
	invVar   [3][4]float64
}

func (h *gaussianHMM3) refreshLogParams() {
	for k := 0; k < 3; k++ {
		h.logPi[k] = math.Log(math.Max(h.pi[k], 1e-12))
		var c float64
		for d := 0; d < 4; d++ {
			v := math.Max(h.vars[k][d], cryptoWeatherHMMVarFloor)
			h.vars[k][d] = v
			h.invVar[k][d] = 1.0 / v
			c += cryptoWeatherLog2Pi + math.Log(v)
		}
		h.logConst[k] = -0.5 * c
		for j := 0; j < 3; j++ {
			h.logTrans[k][j] = math.Log(math.Max(h.trans[k][j], 1e-12))
		}
	}
}

func (h *gaussianHMM3) logEmit(obs [4]float64, k int) float64 {
	var quad float64
	for d := 0; d < 4; d++ {
		diff := obs[d] - h.means[k][d]
		quad += diff * diff * h.invVar[k][d]
	}
	return h.logConst[k] - 0.5*quad
}

func deterministicHMMInit(rows [][4]float64) gaussianHMM3 {
	byVol := make([][4]float64, len(rows))
	copy(byVol, rows)
	sort.Slice(byVol, func(i, j int) bool { return byVol[i][1] < byVol[j][1] })

	cutHigh := int(float64(len(byVol)) * 0.80)
	if cutHigh < 1 {
		cutHigh = 1
	}
	if cutHigh >= len(byVol) {
		cutHigh = len(byVol) - 1
	}
	calm := make([][4]float64, cutHigh)
	copy(calm, byVol[:cutHigh])
	high := byVol[cutHigh:]

	sort.Slice(calm, func(i, j int) bool {
		return calm[i][0]+0.5*calm[i][2] < calm[j][0]+0.5*calm[j][2]
	})
	mid := len(calm) / 2
	if mid < 1 {
		mid = 1
	}
	chop := calm[:mid]
	up := calm[mid:]
	if len(up) == 0 {
		up = calm[len(calm)-1:]
	}

	var hmm gaussianHMM3
	hmm.pi = [3]float64{0.35, 0.45, 0.20}
	hmm.trans = [3][3]float64{
		{0.86, 0.10, 0.04},
		{0.10, 0.84, 0.06},
		{0.05, 0.11, 0.84},
	}
	buckets := [3][][4]float64{up, chop, high}
	for k, bucket := range buckets {
		bn := float64(len(bucket))
		for _, r := range bucket {
			for d := 0; d < 4; d++ {
				hmm.means[k][d] += r[d]
			}
		}
		for d := 0; d < 4; d++ {
			hmm.means[k][d] /= bn
		}
		for _, r := range bucket {
			for d := 0; d < 4; d++ {
				diff := r[d] - hmm.means[k][d]
				hmm.vars[k][d] += diff * diff
			}
		}
		for d := 0; d < 4; d++ {
			hmm.vars[k][d] = math.Max(cryptoWeatherHMMVarFloor, hmm.vars[k][d]/bn)
		}
	}
	hmm.refreshLogParams()
	return hmm
}

func fitGaussianHMM3(rows [][4]float64) gaussianHMM3 {
	hmm := deterministicHMMInit(rows)
	tLen := len(rows)
	logEmit := make([][3]float64, tLen)
	alpha := make([][3]float64, tLen)
	beta := make([][3]float64, tLen)
	prevLL := cryptoWeatherNegInf

	for iter := 0; iter < cryptoWeatherHMMMaxIter; iter++ {
		for t := 0; t < tLen; t++ {
			for k := 0; k < 3; k++ {
				logEmit[t][k] = hmm.logEmit(rows[t], k)
			}
		}
		for k := 0; k < 3; k++ {
			alpha[0][k] = hmm.logPi[k] + logEmit[0][k]
		}
		for t := 1; t < tLen; t++ {
			for j := 0; j < 3; j++ {
				vals := [3]float64{
					alpha[t-1][0] + hmm.logTrans[0][j],
					alpha[t-1][1] + hmm.logTrans[1][j],
					alpha[t-1][2] + hmm.logTrans[2][j],
				}
				alpha[t][j] = logSumExp3(vals) + logEmit[t][j]
			}
		}
		ll := logSumExp3(alpha[tLen-1])

		beta[tLen-1] = [3]float64{}
		for t := tLen - 2; t >= 0; t-- {
			for i := 0; i < 3; i++ {
				vals := [3]float64{
					hmm.logTrans[i][0] + logEmit[t+1][0] + beta[t+1][0],
					hmm.logTrans[i][1] + logEmit[t+1][1] + beta[t+1][1],
					hmm.logTrans[i][2] + logEmit[t+1][2] + beta[t+1][2],
				}
				beta[t][i] = logSumExp3(vals)
			}
		}

		var gammaSum [3]float64
		var piNew [3]float64
		var xiSum [3][3]float64
		for i := 0; i < 3; i++ {
			for j := 0; j < 3; j++ {
				xiSum[i][j] = cryptoWeatherHMMAlpha
			}
		}
		var meanAcc [3][4]float64
		var sqAcc [3][4]float64

		for t := 0; t < tLen; t++ {
			obs := rows[t]
			for k := 0; k < 3; k++ {
				g := math.Exp(math.Max(alpha[t][k]+beta[t][k]-ll, -700.0))
				gammaSum[k] += g
				if t == 0 {
					piNew[k] += g
				}
				for d := 0; d < 4; d++ {
					x := obs[d]
					meanAcc[k][d] += g * x
					sqAcc[k][d] += g * x * x
				}
			}
			if t < tLen-1 {
				for i := 0; i < 3; i++ {
					ai := alpha[t][i] - ll
					for j := 0; j < 3; j++ {
						xiSum[i][j] += math.Exp(math.Max(ai+hmm.logTrans[i][j]+logEmit[t+1][j]+beta[t+1][j], -700.0))
					}
				}
			}
		}

		piTot := piNew[0] + piNew[1] + piNew[2] + 3.0*cryptoWeatherHMMAlpha
		for k := 0; k < 3; k++ {
			hmm.pi[k] = (piNew[k] + cryptoWeatherHMMAlpha) / piTot
			rowTot := xiSum[k][0] + xiSum[k][1] + xiSum[k][2]
			for j := 0; j < 3; j++ {
				hmm.trans[k][j] = xiSum[k][j] / rowTot
			}
			denom := math.Max(gammaSum[k], 1e-9)
			for d := 0; d < 4; d++ {
				m := meanAcc[k][d] / denom
				hmm.means[k][d] = m
				hmm.vars[k][d] = math.Max(cryptoWeatherHMMVarFloor, sqAcc[k][d]/denom-m*m)
			}
		}
		hmm.refreshLogParams()

		if math.Abs(ll-prevLL) < cryptoWeatherHMMTol*math.Max(1.0, math.Abs(prevLL)) {
			break
		}
		prevLL = ll
	}

	hmm.canonicalize()
	return hmm
}

func (h *gaussianHMM3) canonicalize() {
	highIdx := 0
	for k := 1; k < 3; k++ {
		if h.means[k][1] > h.means[highIdx][1] {
			highIdx = k
		}
	}
	rem := make([]int, 0, 2)
	for k := 0; k < 3; k++ {
		if k != highIdx {
			rem = append(rem, k)
		}
	}
	score0 := h.means[rem[0]][0] + 0.5*h.means[rem[0]][2] + 0.5*h.means[rem[0]][3]
	score1 := h.means[rem[1]][0] + 0.5*h.means[rem[1]][2] + 0.5*h.means[rem[1]][3]
	upIdx, chopIdx := rem[0], rem[1]
	if score1 > score0 {
		upIdx, chopIdx = rem[1], rem[0]
	}
	order := [3]int{upIdx, chopIdx, highIdx}

	var next gaussianHMM3
	for i := 0; i < 3; i++ {
		next.pi[i] = h.pi[order[i]]
		next.means[i] = h.means[order[i]]
		next.vars[i] = h.vars[order[i]]
		for j := 0; j < 3; j++ {
			next.trans[i][j] = h.trans[order[i]][order[j]]
		}
	}
	next.refreshLogParams()
	*h = next
}

func (h *gaussianHMM3) filterSequence(obs [][4]float64, temp float64) (post [3]float64, nextPred [3]float64) {
	invT := 1.0 / math.Max(temp, 1e-6)
	var cur [3]float64
	hasCur := false
	for _, row := range obs {
		var prior [3]float64
		if !hasCur {
			prior = h.pi
		} else {
			for j := 0; j < 3; j++ {
				prior[j] = cur[0]*h.trans[0][j] + cur[1]*h.trans[1][j] + cur[2]*h.trans[2][j]
			}
		}
		var logUnnorm [3]float64
		for k := 0; k < 3; k++ {
			logUnnorm[k] = math.Log(math.Max(prior[k], 1e-12)) + h.logEmit(row, k)*invT
		}
		norm := logSumExp3(logUnnorm)
		var sum float64
		for k := 0; k < 3; k++ {
			cur[k] = math.Exp(math.Max(logUnnorm[k]-norm, -700.0))
			sum += cur[k]
		}
		if sum > 0 {
			for k := 0; k < 3; k++ {
				cur[k] /= sum
			}
		}
		hasCur = true
	}
	post = cur
	for j := 0; j < 3; j++ {
		nextPred[j] = post[0]*h.trans[0][j] + post[1]*h.trans[1][j] + post[2]*h.trans[2][j]
	}
	return post, nextPred
}
