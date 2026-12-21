package quant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"intel-hub/internal/diag"
	"intel-hub/internal/market"
)

const (
	symbolLookupTimeout    = 5 * time.Second
	symbolLookupCacheTTL   = 10 * time.Minute
	symbolLookupMaxEntries = 512
)

// SymbolLookupResult returns real-time verified metadata for a ticker across CN/HK/US/CRYPTO.
type SymbolLookupResult struct {
	Found           bool    `json:"found"`
	CanonicalSymbol string  `json:"canonical_symbol,omitempty"`
	Market          string  `json:"market,omitempty"` // CN | HK | US | CRYPTO
	Code            string  `json:"code,omitempty"`
	Name            string  `json:"name,omitempty"`
	EnName          string  `json:"en_name,omitempty"`
	Exchange        string  `json:"exchange,omitempty"`
	Currency        string  `json:"currency,omitempty"`
	LastPrice       float64 `json:"last_price,omitempty"`
	ChangePct       float64 `json:"change_pct,omitempty"`
	LotSize         int     `json:"lot_size,omitempty"`
	Source          string  `json:"source,omitempty"`
	AlreadyWatched  bool    `json:"already_watched"`
	Error           string  `json:"error,omitempty"`
}

type lookupCacheEntry struct {
	res       SymbolLookupResult
	expiresAt time.Time
}

// SymbolLookupService verifies tickers against live market metadata with TTL caching.
type SymbolLookupService struct {
	client *http.Client
	mu     sync.Mutex
	cache  map[string]lookupCacheEntry
	now    func() time.Time
}

func NewSymbolLookupService() *SymbolLookupService {
	return &SymbolLookupService{
		client: &http.Client{Timeout: symbolLookupTimeout},
		cache:  make(map[string]lookupCacheEntry),
		now:    time.Now,
	}
}

// Lookup normalizes raw input (with optional market hint) and resolves verified ticker metadata.
func (s *SymbolLookupService) Lookup(ctx context.Context, raw, marketHint string) SymbolLookupResult {
	q := strings.TrimSpace(raw)
	if q == "" {
		return SymbolLookupResult{Found: false, Error: "请输入要查询的股票或币种代码"}
	}
	canon, mkt, code, err := normalizeLookupInput(q, marketHint)
	if err != nil {
		return SymbolLookupResult{Found: false, Error: fmt.Sprintf("代码格式无效：%s", q)}
	}
	cacheKey := canon
	now := s.now()
	s.mu.Lock()
	if ent, ok := s.cache[cacheKey]; ok && now.Before(ent.expiresAt) {
		res := ent.res
		s.mu.Unlock()
		return res
	}
	s.mu.Unlock()

	lctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	var res SymbolLookupResult
	switch mkt {
	case market.MarketCN:
		res = s.lookupTencentOrYahoo(lctx, canon, mkt, code)
	case market.MarketHK:
		res = s.lookupTencentOrYahoo(lctx, canon, mkt, code)
	case market.MarketUS:
		res = s.lookupYahooUS(lctx, canon, code)
	case market.MarketCrypto:
		res = s.lookupCrypto(lctx, canon, code)
	default:
		res = SymbolLookupResult{Found: false, Error: fmt.Sprintf("暂不支持的市场：%s", mkt)}
	}
	res.AlreadyWatched = false
	if res.Found {
		s.setCache(cacheKey, res, now)
	} else {
		diag.Record(diag.Entry{
			Level:  diag.LevelWarn,
			Source: diag.SourceServer,
			Module: "lookup",
			Code:   "LOOKUP_NOT_FOUND",
			Symbol: canon,
			Detail: fmt.Sprintf("lookup failed for %q: %s", q, res.Error),
		})
	}
	return res
}

func (s *SymbolLookupService) setCache(key string, res SymbolLookupResult, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cache) >= symbolLookupMaxEntries {
		for k, v := range s.cache {
			if now.After(v.expiresAt) {
				delete(s.cache, k)
			}
		}
		if len(s.cache) >= symbolLookupMaxEntries {
			// Evict one arbitrary entry to keep cache bounded.
			for k := range s.cache {
				delete(s.cache, k)
				break
			}
		}
	}
	s.cache[key] = lookupCacheEntry{
		res:       res,
		expiresAt: now.Add(symbolLookupCacheTTL),
	}
}

func normalizeLookupInput(raw, hint string) (string, market.Market, string, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	h := strings.ToLower(strings.TrimSpace(hint))
	if h == "auto" {
		h = ""
	}
	if !strings.Contains(s, ":") {
		inferredMkt := h
		if inferredMkt == "" {
			switch {
			case strings.Contains(s, "/") || strings.HasSuffix(s, "-USDT") || strings.HasSuffix(s, "-USD") || (strings.HasSuffix(s, "USDT") && len(s) > 4):
				inferredMkt = "crypto"
			case strings.HasSuffix(s, ".SH") || strings.HasSuffix(s, ".SZ") || strings.HasSuffix(s, ".BJ"):
				inferredMkt = "cn"
			case (strings.HasPrefix(s, "SH") || strings.HasPrefix(s, "SZ") || strings.HasPrefix(s, "BJ")) && len(s) == 8 && isAllASCII(s[2:]):
				inferredMkt = "cn"
				s = s[2:] + "." + s[:2]
			case strings.HasSuffix(s, ".HK"):
				inferredMkt = "hk"
			case strings.HasPrefix(s, "HK") && len(s) >= 3 && len(s) <= 7 && isAllASCII(s[2:]):
				inferredMkt = "hk"
				s = s[2:]
			case strings.HasSuffix(s, ".US"):
				inferredMkt = "us"
			case isAllASCII(s) && len(s) == 6:
				inferredMkt = "cn"
			case isAllASCII(s) && len(s) >= 1 && len(s) <= 5:
				inferredMkt = "hk"
			default:
				inferredMkt = "us"
			}
		}
		switch inferredMkt {
		case "cn", "cn_stock":
			if (strings.HasPrefix(s, "SH") || strings.HasPrefix(s, "SZ") || strings.HasPrefix(s, "BJ")) && len(s) == 8 && isAllASCII(s[2:]) {
				s = s[2:] + "." + s[:2]
			}
			s = "CN:" + s
		case "hk", "hk_stock":
			if strings.HasPrefix(s, "HK") && len(s) >= 3 && len(s) <= 7 && isAllASCII(s[2:]) {
				s = s[2:]
			}
			s = "HK:" + s
		case "us", "us_stock":
			s = "US:" + s
		case "crypto":
			s = strings.ReplaceAll(s, "-", "/")
			if !strings.Contains(s, "/") {
				if strings.HasSuffix(s, "USDT") && len(s) > 4 {
					s = s[:len(s)-4] + "/USDT"
				} else if strings.HasSuffix(s, "USD") && len(s) > 3 {
					s = s[:len(s)-3] + "/USD"
				} else {
					s = s + "/USDT"
				}
			}
			s = "CRYPTO:" + s
		}
	}
	canon, mkt, code, err := market.NormalizeSymbol(s)
	if err != nil {
		return "", "", "", err
	}
	return canon, mkt, stripMarketSuffix(mkt, code), nil
}

func isAllASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func stripMarketSuffix(mkt market.Market, code string) string {
	switch mkt {
	case market.MarketCN:
		if dot := strings.IndexByte(code, '.'); dot > 0 {
			return code[:dot]
		}
	case market.MarketHK:
		return strings.TrimSuffix(code, ".HK")
	case market.MarketUS:
		return strings.TrimSuffix(code, ".US")
	}
	return code
}

func (s *SymbolLookupService) lookupTencentOrYahoo(ctx context.Context, canon string, mkt market.Market, code string) SymbolLookupResult {
	pctx, pcancel := context.WithTimeout(ctx, 3*time.Second)
	res, ok := s.lookupTencent(pctx, canon, mkt, code)
	pcancel()
	if ok {
		return res
	}
	diag.Record(diag.Entry{
		Level:  diag.LevelWarn,
		Source: diag.SourceServer,
		Module: "lookup",
		Code:   "LOOKUP_UPSTREAM_FAIL",
		Symbol: canon,
		Detail: "tencent lookup failed; falling back to yahoo",
	})
	fctx, fcancel := context.WithTimeout(ctx, 3*time.Second)
	res, ok = s.lookupYahooChartMeta(fctx, canon, mkt, code)
	fcancel()
	if ok {
		return res
	}
	label := "A股"
	if mkt == market.MarketHK {
		label = "港股"
	}
	return SymbolLookupResult{
		Found:           false,
		CanonicalSymbol: canon,
		Market:          string(mkt),
		Code:            code,
		Error:           fmt.Sprintf("未在%s市场找到代码 %s，请核对输入", label, code),
	}
}

func tencentCode(mkt market.Market, canon, code string) string {
	bare := stripMarketSuffix(mkt, code)
	if mkt == market.MarketHK {
		return "hk" + bare
	}
	if strings.HasSuffix(canon, ".SH") {
		return "sh" + bare
	}
	if strings.HasSuffix(canon, ".BJ") {
		return "bj" + bare
	}
	return "sz" + bare
}

func (s *SymbolLookupService) lookupTencent(ctx context.Context, canon string, mkt market.Market, code string) (SymbolLookupResult, bool) {
	qCode := tencentCode(mkt, canon, code)
	endpoint := "https://qt.gtimg.cn/q=" + url.QueryEscape(qCode)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return SymbolLookupResult{}, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := s.client.Do(req)
	if err != nil {
		return SymbolLookupResult{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SymbolLookupResult{}, false
	}
	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	if err != nil {
		return SymbolLookupResult{}, false
	}
	decoded := decodeGB18030(rawBytes)
	return parseTencentQuote(decoded, canon, mkt, code)
}

func decodeGB18030(b []byte) string {
	r := transform.NewReader(strings.NewReader(string(b)), simplifiedchinese.GB18030.NewDecoder())
	out, err := io.ReadAll(r)
	if err != nil {
		return string(b)
	}
	return string(out)
}

func parseTencentQuote(body, canon string, mkt market.Market, code string) (SymbolLookupResult, bool) {
	start := strings.IndexByte(body, '"')
	end := strings.LastIndexByte(body, '"')
	if start < 0 || end <= start+1 {
		return SymbolLookupResult{}, false
	}
	fields := strings.Split(body[start+1:end], "~")
	if len(fields) < 5 {
		return SymbolLookupResult{}, false
	}
	name := strings.TrimSpace(fields[1])
	if name == "" {
		return SymbolLookupResult{}, false
	}
	lastPrice, _ := strconv.ParseFloat(strings.TrimSpace(fields[3]), 64)
	prevClose, _ := strconv.ParseFloat(strings.TrimSpace(fields[4]), 64)
	if lastPrice <= 0 && prevClose <= 0 {
		return SymbolLookupResult{}, false
	}
	if lastPrice <= 0 {
		lastPrice = prevClose
	}
	changePct := 0.0
	parsedChg := false
	if len(fields) > 32 {
		if chg, err := strconv.ParseFloat(strings.TrimSpace(fields[32]), 64); err == nil {
			changePct = chg
			parsedChg = true
		}
	}
	if !parsedChg && prevClose > 0 {
		changePct = (lastPrice - prevClose) / prevClose * 100.0
	}
	res := SymbolLookupResult{
		Found:           true,
		CanonicalSymbol: canon,
		Market:          string(mkt),
		Code:            code,
		Name:            name,
		LastPrice:       lastPrice,
		ChangePct:       round2(changePct),
		LotSize:         100,
		Source:          "tencent_qt",
	}
	if mkt == market.MarketHK {
		res.Exchange = "HKEX"
		res.Currency = "HKD"
		res.LotSize = 0 // Avoid fabricating HK board lot (varies 100/200/400/500/1000 per ticker)
		if len(fields) > 46 && strings.TrimSpace(fields[46]) != "" {
			res.EnName = strings.TrimSpace(fields[46])
		}
	} else {
		res.Currency = "CNY"
		switch {
		case strings.HasSuffix(canon, ".SH"):
			res.Exchange = "SSE"
		case strings.HasSuffix(canon, ".BJ"):
			res.Exchange = "BSE"
		default:
			res.Exchange = "SZSE"
		}
	}
	return res, true
}

func (s *SymbolLookupService) lookupYahooUS(ctx context.Context, canon, code string) SymbolLookupResult {
	if res, ok := s.lookupYahooChartMeta(ctx, canon, market.MarketUS, code); ok {
		return res
	}
	return SymbolLookupResult{
		Found:           false,
		CanonicalSymbol: canon,
		Market:          string(market.MarketUS),
		Code:            code,
		Error:           fmt.Sprintf("未在美股市场找到代码 %s，请核对输入", code),
	}
}

func yahooSymbolForLookup(canon string, mkt market.Market, code string) string {
	bare := stripMarketSuffix(mkt, code)
	switch mkt {
	case market.MarketCN:
		if strings.HasSuffix(canon, ".SH") {
			return bare + ".SS"
		}
		if strings.HasSuffix(canon, ".BJ") {
			return bare + ".BJ"
		}
		return bare + ".SZ"
	case market.MarketHK:
		trimmed := strings.TrimLeft(bare, "0")
		if len(trimmed) < 4 {
			trimmed = strings.Repeat("0", 4-len(trimmed)) + trimmed
		}
		return trimmed + ".HK"
	default:
		return strings.ReplaceAll(bare, ".", "-")
	}
}

func (s *SymbolLookupService) lookupYahooChartMeta(ctx context.Context, canon string, mkt market.Market, code string) (SymbolLookupResult, bool) {
	ySym := yahooSymbolForLookup(canon, mkt, code)
	endpoint := "https://query1.finance.yahoo.com/v8/finance/chart/" + url.PathEscape(ySym) + "?range=5d&interval=1d"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return SymbolLookupResult{}, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := s.client.Do(req)
	if err != nil {
		return SymbolLookupResult{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SymbolLookupResult{}, false
	}
	var payload struct {
		Chart struct {
			Result []struct {
				Meta struct {
					Symbol             string  `json:"symbol"`
					Currency           string  `json:"currency"`
					ExchangeName       string  `json:"exchangeName"`
					FullExchangeName   string  `json:"fullExchangeName"`
					ShortName          string  `json:"shortName"`
					LongName           string  `json:"longName"`
					RegularMarketPrice float64 `json:"regularMarketPrice"`
					PreviousClose      float64 `json:"previousClose"`
					ChartPreviousClose float64 `json:"chartPreviousClose"`
				} `json:"meta"`
			} `json:"result"`
		} `json:"chart"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128*1024)).Decode(&payload); err != nil {
		return SymbolLookupResult{}, false
	}
	if len(payload.Chart.Result) == 0 {
		return SymbolLookupResult{}, false
	}
	meta := payload.Chart.Result[0].Meta
	prev := meta.PreviousClose
	if prev <= 0 {
		prev = meta.ChartPreviousClose
	}
	if meta.RegularMarketPrice <= 0 && prev <= 0 {
		return SymbolLookupResult{}, false
	}
	name := strings.TrimSpace(meta.ShortName)
	if name == "" {
		name = strings.TrimSpace(meta.LongName)
	}
	if name == "" {
		name = code
	}
	enName := strings.TrimSpace(meta.LongName)
	if enName == "" {
		enName = name
	}
	chg := 0.0
	if prev > 0 && meta.RegularMarketPrice > 0 {
		chg = (meta.RegularMarketPrice - prev) / prev * 100.0
	}
	lot := 1
	if mkt == market.MarketCN {
		lot = 100
	} else if mkt == market.MarketHK {
		lot = 0
	}
	ex := strings.TrimSpace(meta.ExchangeName)
	if ex == "" {
		ex = strings.TrimSpace(meta.FullExchangeName)
	}
	return SymbolLookupResult{
		Found:           true,
		CanonicalSymbol: canon,
		Market:          string(mkt),
		Code:            code,
		Name:            name,
		EnName:          enName,
		Exchange:        ex,
		Currency:        strings.TrimSpace(meta.Currency),
		LastPrice:       meta.RegularMarketPrice,
		ChangePct:       round2(chg),
		LotSize:         lot,
		Source:          "yahoo_chart",
	}, true
}

func (s *SymbolLookupService) lookupCrypto(ctx context.Context, canon, code string) SymbolLookupResult {
	parts := strings.Split(code, "/")
	base := code
	quote := "USDT"
	if len(parts) == 2 {
		base = parts[0]
		quote = parts[1]
	}
	pctx, pcancel := context.WithTimeout(ctx, 3*time.Second)
	res, ok := s.lookupOKX(pctx, canon, code, base, quote)
	pcancel()
	if ok {
		return res
	}
	diag.Record(diag.Entry{
		Level:  diag.LevelWarn,
		Source: diag.SourceServer,
		Module: "lookup",
		Code:   "LOOKUP_UPSTREAM_FAIL",
		Symbol: canon,
		Detail: "okx ticker lookup failed; falling back to binance",
	})
	fctx, fcancel := context.WithTimeout(ctx, 3*time.Second)
	res, ok = s.lookupBinance(fctx, canon, code, base, quote)
	fcancel()
	if ok {
		return res
	}
	return SymbolLookupResult{
		Found:           false,
		CanonicalSymbol: canon,
		Market:          string(market.MarketCrypto),
		Code:            code,
		Error:           fmt.Sprintf("未在主流交易所找到交易对 %s，请核对输入", code),
	}
}

func (s *SymbolLookupService) lookupOKX(ctx context.Context, canon, code, base, quote string) (SymbolLookupResult, bool) {
	instID := base + "-" + quote
	endpoint := "https://www.okx.com/api/v5/market/ticker?instId=" + url.QueryEscape(instID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return SymbolLookupResult{}, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := s.client.Do(req)
	if err != nil {
		return SymbolLookupResult{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SymbolLookupResult{}, false
	}
	var payload struct {
		Code string `json:"code"`
		Data []struct {
			InstID string `json:"instId"`
			Last   string `json:"last"`
			Open24 string `json:"open24h"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32*1024)).Decode(&payload); err != nil {
		return SymbolLookupResult{}, false
	}
	if payload.Code != "0" || len(payload.Data) == 0 {
		return SymbolLookupResult{}, false
	}
	last, _ := strconv.ParseFloat(payload.Data[0].Last, 64)
	open24, _ := strconv.ParseFloat(payload.Data[0].Open24, 64)
	if last <= 0 {
		return SymbolLookupResult{}, false
	}
	chg := 0.0
	if open24 > 0 {
		chg = (last - open24) / open24 * 100.0
	}
	return SymbolLookupResult{
		Found:           true,
		CanonicalSymbol: canon,
		Market:          string(market.MarketCrypto),
		Code:            code,
		Name:            fmt.Sprintf("%s 现货 (%s)", base, code),
		EnName:          code,
		Exchange:        "OKX",
		Currency:        quote,
		LastPrice:       last,
		ChangePct:       round2(chg),
		LotSize:         1,
		Source:          "okx_ticker",
	}, true
}

func (s *SymbolLookupService) lookupBinance(ctx context.Context, canon, code, base, quote string) (SymbolLookupResult, bool) {
	bSym := base + quote
	endpoint := "https://data-api.binance.vision/api/v3/ticker/24hr?symbol=" + url.QueryEscape(bSym)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return SymbolLookupResult{}, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := s.client.Do(req)
	if err != nil {
		return SymbolLookupResult{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SymbolLookupResult{}, false
	}
	var payload struct {
		Symbol             string `json:"symbol"`
		LastPrice          string `json:"lastPrice"`
		PriceChangePercent string `json:"priceChangePercent"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32*1024)).Decode(&payload); err != nil {
		return SymbolLookupResult{}, false
	}
	last, _ := strconv.ParseFloat(payload.LastPrice, 64)
	if last <= 0 {
		return SymbolLookupResult{}, false
	}
	chg, _ := strconv.ParseFloat(payload.PriceChangePercent, 64)
	return SymbolLookupResult{
		Found:           true,
		CanonicalSymbol: canon,
		Market:          string(market.MarketCrypto),
		Code:            code,
		Name:            fmt.Sprintf("%s 现货 (%s)", base, code),
		EnName:          code,
		Exchange:        "Binance",
		Currency:        quote,
		LastPrice:       last,
		ChangePct:       round2(chg),
		LotSize:         1,
		Source:          "binance_24hr",
	}, true
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
