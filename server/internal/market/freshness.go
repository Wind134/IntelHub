package market

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	// ErrMarketStale indicates that live market data exceeded the freshness deadline during an active session.
	ErrMarketStale = errors.New("market data is stale")
	// ErrMarketClosed indicates that an operation required an active trading session.
	ErrMarketClosed = errors.New("market is outside trading session")
)

const (
	DefaultStockFreshTTL  = 90 * time.Second
	DefaultCryptoFreshTTL = 30 * time.Second
)

// MarketFreshness reports per-market live feed health without contaminating unrelated markets.
type MarketFreshness struct {
	Market      Market `json:"market"`
	Status      string `json:"status"` // FRESH | STALE | CLOSED
	LastTickAt  int64  `json:"last_tick_at"`
	LastSymbol  string `json:"last_symbol,omitempty"`
	AgeSec      int64  `json:"age_sec"`
	TTLSec      int64  `json:"ttl_sec"`
	InSession   bool   `json:"in_session"`
	Reason      string `json:"reason,omitempty"`
}

// FreshnessGuard tracks per-market feed liveness independently.
type FreshnessGuard struct {
	mu         sync.RWMutex
	cal        *Calendar
	stockTTL   time.Duration
	cryptoTTL  time.Duration
	nowFn      func() time.Time
	lastTickAt map[Market]time.Time
	lastSymbol map[Market]string
}

func NewFreshnessGuard(cal *Calendar) *FreshnessGuard {
	if cal == nil {
		cal = NewCalendar()
	}
	return &FreshnessGuard{
		cal:        cal,
		stockTTL:   DefaultStockFreshTTL,
		cryptoTTL:  DefaultCryptoFreshTTL,
		nowFn:      time.Now,
		lastTickAt: make(map[Market]time.Time),
		lastSymbol: make(map[Market]string),
	}
}

// SetTTLs overrides freshness thresholds for stocks and crypto (intended for tests or tuning).
func (g *FreshnessGuard) SetTTLs(stockTTL, cryptoTTL time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if stockTTL > 0 {
		g.stockTTL = stockTTL
	}
	if cryptoTTL > 0 {
		g.cryptoTTL = cryptoTTL
	}
}

// SetClock overrides the clock source for deterministic tests.
func (g *FreshnessGuard) SetClock(fn func() time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if fn != nil {
		g.nowFn = fn
	}
}

func (g *FreshnessGuard) ttlFor(m Market) time.Duration {
	if m == MarketCrypto {
		return g.cryptoTTL
	}
	return g.stockTTL
}

// TTLFor returns the configured freshness threshold for the given market.
func (g *FreshnessGuard) TTLFor(m Market) time.Duration {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.ttlFor(m)
}

// RecordTick updates the liveness timestamp strictly for the target market.
func (g *FreshnessGuard) RecordTick(m Market, symbol string, at time.Time) {
	if m == "" {
		if _, parsedMkt, _, err := NormalizeSymbol(symbol); err == nil {
			m = parsedMkt
		}
	}
	if m == "" {
		return
	}
	g.mu.Lock()
	if at.IsZero() {
		at = g.nowFn()
	}
	if prev, ok := g.lastTickAt[m]; !ok || at.After(prev) {
		g.lastTickAt[m] = at
		if symbol != "" {
			g.lastSymbol[m] = symbol
		}
	}
	g.mu.Unlock()
}

// Evaluate computes the current freshness state of market m.
func (g *FreshnessGuard) Evaluate(m Market) MarketFreshness {
	g.mu.RLock()
	now := g.nowFn()
	ttl := g.ttlFor(m)
	last, hasTick := g.lastTickAt[m]
	sym := g.lastSymbol[m]
	g.mu.RUnlock()

	inSession := g.cal.IsTradingSession(m, now)
	res := MarketFreshness{
		Market:     m,
		TTLSec:     int64(ttl.Seconds()),
		InSession:  inSession,
		LastSymbol: sym,
	}
	if hasTick {
		res.LastTickAt = last.Unix()
		age := now.Sub(last)
		if age < 0 {
			age = 0
		}
		res.AgeSec = int64(age.Seconds())
	}

	if !inSession {
		res.Status = "CLOSED"
		res.Reason = "休市时段"
		return res
	}
	if !hasTick {
		res.Status = "STALE"
		res.Reason = fmt.Sprintf("%s 交易时段内尚未收到行情推送", m)
		return res
	}
	if now.Sub(last) > ttl {
		res.Status = "STALE"
		res.Reason = fmt.Sprintf("%s 行情已超时 %ds（阈值 %ds）", m, res.AgeSec, res.TTLSec)
		return res
	}
	res.Status = "FRESH"
	return res
}

// CheckOpenAndFresh rejects if market m is outside trading hours or stale.
func (g *FreshnessGuard) CheckOpenAndFresh(m Market) error {
	st := g.Evaluate(m)
	switch st.Status {
	case "FRESH":
		return nil
	case "CLOSED":
		return fmt.Errorf("%w (%s)", ErrMarketClosed, m)
	default:
		return fmt.Errorf("%w: %s", ErrMarketStale, st.Reason)
	}
}

// Snapshot returns the freshness status of all four markets independently.
func (g *FreshnessGuard) Snapshot() []MarketFreshness {
	mkts := AllMarkets()
	out := make([]MarketFreshness, 0, len(mkts))
	for _, m := range mkts {
		out = append(out, g.Evaluate(m))
	}
	return out
}
