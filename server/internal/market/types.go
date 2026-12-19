package market

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

// Market identifies one of the four supported asset universes.
type Market string

const (
	MarketCN     Market = "CN"
	MarketHK     Market = "HK"
	MarketUS     Market = "US"
	MarketCrypto Market = "CRYPTO"
)

var (
	cnCodeRe  = regexp.MustCompile(`^[0-9]{6}\.(SH|SZ|BJ)$`)
	hkDigits  = regexp.MustCompile(`^[0-9]{1,5}$`)
	usCodeRe  = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.\-]{0,15}$`)
	pairSlash = regexp.MustCompile(`^[A-Z0-9]{2,12}/[A-Z0-9]{2,10}$`)
)

// AllMarkets lists every supported market in canonical display order.
func AllMarkets() []Market {
	return []Market{MarketCN, MarketHK, MarketUS, MarketCrypto}
}

// ParseMarket normalizes a market string into a canonical Market constant.
func ParseMarket(raw string) (Market, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "CN", "ASHARE", "A_SHARE":
		return MarketCN, nil
	case "HK":
		return MarketHK, nil
	case "US":
		return MarketUS, nil
	case "CRYPTO":
		return MarketCrypto, nil
	default:
		return "", fmt.Errorf("unsupported market: %q", raw)
	}
}

// Instrument describes static exchange trading rules for a canonical symbol.
type Instrument struct {
	Symbol           string  `json:"symbol"`
	Market           Market  `json:"market"`
	Code             string  `json:"code"`
	Name             string  `json:"name"`
	LotSize          float64 `json:"lot_size"`
	PriceStep        float64 `json:"price_step"`
	Currency         string  `json:"currency"`
	MinOrderNotional float64 `json:"min_order_notional"`
	UpdatedAt        int64   `json:"updated_at"`
}

// DefaultCurrency returns the native settlement currency for a market.
func DefaultCurrency(m Market) string {
	switch m {
	case MarketCN:
		return "RMB"
	case MarketHK:
		return "HKD"
	case MarketUS:
		return "USD"
	case MarketCrypto:
		return "USDT"
	default:
		return "USD"
	}
}

// NormalizeSymbol converts raw market/symbol inputs into canonical form
// (e.g. "CN:600519.SH", "HK:00700.HK", "US:AAPL.US", "CRYPTO:BTC/USDT").
func NormalizeSymbol(raw string) (canonical string, mkt Market, code string, err error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return "", "", "", fmt.Errorf("empty symbol")
	}

	var explicitMkt Market
	body := s
	if idx := strings.IndexByte(s, ':'); idx > 0 {
		prefix := s[:idx]
		rest := strings.TrimSpace(s[idx+1:])
		if m, perr := ParseMarket(prefix); perr == nil {
			explicitMkt = m
			body = rest
		} else if strings.Contains(rest, "USDT") || strings.Contains(rest, "USDC") || strings.Contains(s, "/") {
			// Handle CCXT perpetual style like "BTC/USDT:USDT"
			explicitMkt = MarketCrypto
			body = strings.SplitN(s, ":", 2)[0]
		}
	}

	switch explicitMkt {
	case MarketCN:
		return normalizeCN(body)
	case MarketHK:
		return normalizeHK(body)
	case MarketUS:
		return normalizeUS(body)
	case MarketCrypto:
		return normalizeCrypto(body)
	}

	// Infer market when prefix was omitted.
	switch {
	case strings.Contains(body, "/"):
		return normalizeCrypto(body)
	case cnCodeRe.MatchString(body):
		return normalizeCN(body)
	case strings.HasSuffix(body, ".HK"):
		return normalizeHK(body)
	case strings.HasSuffix(body, ".US"):
		return normalizeUS(body)
	default:
		return "", "", "", fmt.Errorf("ambiguous symbol %q: prefix with CN:, HK:, US:, or CRYPTO:", raw)
	}
}

func normalizeCN(body string) (string, Market, string, error) {
	if !cnCodeRe.MatchString(body) {
		if len(body) == 6 && isDigits(body) {
			switch body[0] {
			case '5', '6':
				body += ".SH"
			case '0', '1', '3':
				body += ".SZ"
			case '4', '8', '9':
				body += ".BJ"
			}
		}
	}
	if !cnCodeRe.MatchString(body) {
		return "", "", "", fmt.Errorf("invalid CN symbol: %q", body)
	}
	return "CN:" + body, MarketCN, body, nil
}

func normalizeHK(body string) (string, Market, string, error) {
	num := strings.TrimSuffix(body, ".HK")
	if !hkDigits.MatchString(num) {
		return "", "", "", fmt.Errorf("invalid HK symbol: %q", body)
	}
	padded := fmt.Sprintf("%05s.HK", num)
	return "HK:" + padded, MarketHK, padded, nil
}

func normalizeUS(body string) (string, Market, string, error) {
	ticker := strings.TrimSuffix(body, ".US")
	if !usCodeRe.MatchString(ticker) {
		return "", "", "", fmt.Errorf("invalid US symbol: %q", body)
	}
	code := ticker + ".US"
	return "US:" + code, MarketUS, code, nil
}

var singleAssetCryptoSuffixes = map[string]bool{
	"STETH": true, "WSTETH": true, "CBETH": true, "WBETH": true, "RETH": true,
	"CBBTC": true, "WBTC": true, "TBTC": true, "FBTC": true,
	"PYUSD": true, "CRVUSD": true, "RLUSD": true, "USDE": true, "FDUSD": true,
	"GHO": true, "FRAX": true, "SUSD": true, "USDS": true, "TUSD": true,
}

func normalizeCrypto(body string) (string, Market, string, error) {
	base := strings.SplitN(strings.ToUpper(strings.TrimSpace(body)), ":", 2)[0]
	base = strings.ReplaceAll(base, "-", "/")
	base = strings.ReplaceAll(base, "_", "/")
	if !strings.Contains(base, "/") {
		matched := false
		if !singleAssetCryptoSuffixes[base] {
			// Split known quote suffixes first so compact pairs like SOLUSDT don't become SOLUSDT/USDT.
			for _, quote := range []string{"USDT", "USDC", "FDUSD", "USD", "BTC", "ETH"} {
				if len(base) > len(quote)+1 && strings.HasSuffix(base, quote) {
					base = strings.TrimSuffix(base, quote) + "/" + quote
					matched = true
					break
				}
			}
		}
		if !matched && len(base) >= 2 && len(base) <= 10 {
			base += "/USDT"
		}
	}
	if !pairSlash.MatchString(base) {
		return "", "", "", fmt.Errorf("invalid CRYPTO symbol: %q", body)
	}
	return "CRYPTO:" + base, MarketCrypto, base, nil
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// Bar represents an unadjusted OHLCV candle keyed by its UTC bar-close timestamp in milliseconds.
type Bar struct {
	Symbol      string  `json:"symbol"`
	Timeframe   string  `json:"timeframe"`
	CloseTimeMS int64   `json:"close_time_ms"`
	Open        float64 `json:"open"`
	High        float64 `json:"high"`
	Low         float64 `json:"low"`
	Close       float64 `json:"close"`
	Volume      float64 `json:"volume"`
	Turnover    float64 `json:"turnover,omitempty"`
	Adjusted    bool    `json:"adjusted"`
	Source      string  `json:"source,omitempty"`
}

// Valid checks bar invariants before allowing storage or strategy evaluation.
func (b Bar) Valid() error {
	if strings.TrimSpace(b.Symbol) == "" {
		return fmt.Errorf("bar symbol is empty")
	}
	if b.CloseTimeMS <= 0 {
		return fmt.Errorf("bar close_time_ms must be positive")
	}
	vals := []float64{b.Open, b.High, b.Low, b.Close, b.Volume, b.Turnover}
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("bar contains non-finite value")
		}
	}
	if b.Open <= 0 || b.High <= 0 || b.Low <= 0 || b.Close <= 0 {
		return fmt.Errorf("bar prices must be positive")
	}
	if b.High < b.Open || b.High < b.Close || b.Low > b.Open || b.Low > b.Close || b.High < b.Low {
		return fmt.Errorf("bar OHLC bounds invalid: O=%.4f H=%.4f L=%.4f C=%.4f", b.Open, b.High, b.Low, b.Close)
	}
	if b.Volume < 0 || b.Turnover < 0 {
		return fmt.Errorf("bar volume/turnover must be non-negative")
	}
	return nil
}
