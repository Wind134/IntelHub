package quant

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"intel-hub/internal/diag"
	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
)

var (
	ErrKillSwitchActive = errors.New("global kill-switch is active")
	ErrHASafeModeActive = errors.New("HA-SafeMode blocks opening new positions on standby node")
	ErrAccountFrozen    = errors.New("account frozen due to reconciliation drift")
	ErrTrdEnvMismatch   = errors.New("sidecar TrdEnv/dry_run mismatches DryRunOnly risk policy")
	ErrReverseConflict            = errors.New("reverse position conflict: close existing opposite side first")
	ErrIntentExpired              = errors.New("order intent approval TTL expired")
	ErrSlippageExceeded           = errors.New("current price drifted beyond max allowed slippage")
	ErrMarketPriceStale           = errors.New("latest market bar stale or missing for live approval")
	ErrInstrumentMetadataRequired = errors.New("instrument lot_size metadata required before buying")
	ErrInsufficientCash           = errors.New("insufficient account cash for buy fill")
)

// OrderExecutionStatus reports real execution state of an order placed on an external broker sidecar.
type OrderExecutionStatus struct {
	BrokerOrderID string  `json:"broker_order_id"`
	Status        string  `json:"status"` // SUBMITTED | PARTIALLY_FILLED | FILLED | CANCELLED | REJECTED
	FilledQty     float64 `json:"filled_qty"`
	AvgFillPrice  float64 `json:"avg_fill_price"`
	Fee           float64 `json:"fee"`
	RejectReason  string  `json:"reject_reason,omitempty"`
}

// BrokerAdapter abstracts execution sidecars (broker-futu, freqtrade, or shadow ledger).
type BrokerAdapter interface {
	Name() string
	LiveMode(ctx context.Context) (dryRun bool, trdEnv string, err error)
	SubmitLimitOrder(ctx context.Context, intent ledger.OrderIntent) (brokerOrderID string, err error)
	FetchOrderStatus(ctx context.Context, brokerOrderID string) (OrderExecutionStatus, error)
	CancelAllOrders(ctx context.Context) error
	FetchAccountState(ctx context.Context) (equity float64, positions map[string]float64, err error)
}

type ProposeRequest struct {
	IntentID        string  `json:"intent_id"`
	AccountID       string  `json:"account_id"`
	Symbol          string  `json:"symbol"`
	Side            string  `json:"side"` // BUY | SELL
	Sector          string  `json:"sector,omitempty"`
	Qty             float64 `json:"qty"`  // Required for SELL; optional for BUY (computed via ATR/risk if 0)
	RefPrice        float64 `json:"ref_price"`
	PrevClose       float64 `json:"prev_close"`
	StopLoss        float64 `json:"stop_loss"`
	ATR             float64 `json:"atr"`
	MaxRiskPct      float64 `json:"max_risk_pct"`
	MaxSlippagePct  float64 `json:"max_slippage_pct"`
	Rationale       string  `json:"rationale"`
	IsEmergencyExit bool    `json:"is_emergency_exit"`
	IsST            bool    `json:"is_st,omitempty"`
	AllowOfflineSim bool    `json:"allow_offline_sim,omitempty"`
}

// PositionView enriches a persisted position with live mark-to-market metrics from BarStore.
type PositionView struct {
	ledger.Position
	LastPrice        float64 `json:"last_price"`
	MarketValue      float64 `json:"market_value"`
	UnrealizedPnL    float64 `json:"unrealized_pnl"`
	UnrealizedPnLPct float64 `json:"unrealized_pnl_pct"`
}

// ClosedTradeStats tracks cumulative realized outcomes for win-rate KPI reporting.
type ClosedTradeStats struct {
	ClosedTrades int     `json:"closed_trades"`
	WinTrades    int     `json:"win_trades"`
	LossTrades   int     `json:"loss_trades"`
	RealizedPnL  float64 `json:"realized_pnl"`
	WinRatePct   float64 `json:"win_rate_pct"`
}

type PlatformSnapshot struct {
	HASafeMode       bool                     `json:"ha_safe_mode"`
	HASafeModeReason string                   `json:"ha_safe_mode_reason,omitempty"`
	KillSwitchActive bool                     `json:"kill_switch_active"`
	DryRunOnly       bool                     `json:"dry_run_only"`
	MarketFreshness  []market.MarketFreshness `json:"market_freshness"`
	Accounts         []ledger.Account         `json:"accounts"`
	PendingIntents   []ledger.OrderIntent     `json:"pending_intents"`
	RecentIntents    []ledger.OrderIntent     `json:"recent_intents"`
	OpenPositions    []PositionView           `json:"open_positions"`
	ClosedTrades     int                      `json:"closed_trades"`
	WinTrades        int                      `json:"win_trades"`
	LossTrades       int                      `json:"loss_trades"`
	RealizedPnL      float64                  `json:"realized_pnl"`
	WinRatePct       float64                  `json:"win_rate_pct"`
	BufferedSymbols  int                      `json:"buffered_symbols"`
	AuditEntries     int                      `json:"audit_entries"`
	AuditValid       bool                     `json:"audit_valid"`
	UpdatedAt        int64                    `json:"updated_at"`
}

// Gateway coordinates Phase 0+ multi-market safety gates, sizing, TTL approval, and fenced execution.
type Gateway struct {
	mu               sync.RWMutex
	approveMu        sync.Mutex
	fillMu           sync.Mutex
	service          *Service
	ledger           *ledger.Repo
	freshness        *market.FreshnessGuard
	bars             *market.BarStore
	cal              *market.Calendar
	adapters         map[string]BrokerAdapter
	fxRates          map[string]float64 // "FROM->TO": rate
	marketRegimes    map[market.Market]RegimeExposure
	sectorCrowding   map[string]float64
	lossCooldowns    map[string]int64
	activeStrategies map[market.Market][]string
	closedStats      ClosedTradeStats
	exitCfg          ExitConfig
	haSafeMode       atomic.Bool
	haSafeModeReason string
	nowFn            func() time.Time
	intentTTL        time.Duration
}

func NewGateway(svc *Service, led *ledger.Repo, fg *market.FreshnessGuard, bars *market.BarStore, cal *market.Calendar) *Gateway {
	if cal == nil {
		cal = market.NewCalendar()
	}
	if fg == nil {
		fg = market.NewFreshnessGuard(cal)
	}
	if bars == nil {
		bars = market.NewBarStore(market.DefaultRingCapacity, cal)
	}
	gw := &Gateway{
		service:   svc,
		ledger:    led,
		freshness: fg,
		bars:      bars,
		cal:       cal,
		adapters:         make(map[string]BrokerAdapter),
		marketRegimes:    make(map[market.Market]RegimeExposure),
		sectorCrowding:   make(map[string]float64),
		lossCooldowns:    make(map[string]int64),
		activeStrategies: make(map[market.Market][]string),
		exitCfg:          DefaultExitConfig(),
		fxRates: map[string]float64{
			"USD->HKD":  7.80,
			"HKD->USD":  1.0 / 7.80,
			"RMB->HKD":  1.08,
			"HKD->RMB":  1.0 / 1.08,
			"USDT->USD": 1.0,
			"USD->USDT": 1.0,
			"RMB->USD":  1.0 / 7.20,
			"USD->RMB":  7.20,
		},
		nowFn:     time.Now,
		intentTTL: 5 * time.Minute,
	}
	gw.loadRiskState(context.Background())
	return gw
}

const (
	riskKeyLossCooldowns  = "loss_cooldowns"
	riskKeySectorCrowding = "sector_crowding"
	riskKeyMarketRegimes  = "market_regimes"
	riskKeyClosedStats    = "closed_trade_stats"
)

func (g *Gateway) loadRiskState(ctx context.Context) {
	if g.ledger == nil {
		return
	}
	all, err := g.ledger.LoadAllRiskState(ctx)
	if err != nil {
		return
	}
	nowUnix := g.now().Unix()
	g.mu.Lock()
	defer g.mu.Unlock()
	if raw, ok := all[riskKeyLossCooldowns]; ok && raw != "" {
		var m map[string]int64
		if json.Unmarshal([]byte(raw), &m) == nil {
			for sym, until := range m {
				if until > nowUnix {
					g.lossCooldowns[sym] = until
				}
			}
		}
	}
	if raw, ok := all[riskKeySectorCrowding]; ok && raw != "" {
		var m map[string]float64
		if json.Unmarshal([]byte(raw), &m) == nil {
			g.sectorCrowding = m
		}
	}
	if raw, ok := all[riskKeyMarketRegimes]; ok && raw != "" {
		var m map[market.Market]RegimeExposure
		if json.Unmarshal([]byte(raw), &m) == nil {
			g.marketRegimes = m
		}
	}
	if raw, ok := all[riskKeyClosedStats]; ok && raw != "" {
		var cs ClosedTradeStats
		if json.Unmarshal([]byte(raw), &cs) == nil {
			g.closedStats = cs
		}
	}
}

func (g *Gateway) persistRiskState(key string, val any) {
	if g.ledger == nil {
		return
	}
	b, err := json.Marshal(val)
	if err != nil {
		return
	}
	if err := g.ledger.SetRiskState(context.Background(), key, string(b)); err != nil {
		log.Printf("[quant-gw] persist risk state %s failed: %v", key, err)
	}
}

// ShouldAutoExecute decides whether an order intent may bypass manual approval (fail-closed on errors/REAL).
func (g *Gateway) ShouldAutoExecute(ctx context.Context, accountID string, intent ledger.OrderIntent) bool {
	if g == nil || g.ledger == nil {
		return false
	}
	pol := g.LoadPolicy(ctx)
	if intent.IsEmergencyExit && pol.AutoExecuteEmergencyStop {
		return true
	}
	if strings.EqualFold(intent.ExpectedTrdEnv, "REAL") {
		return !pol.RealRequireApproval
	}
	acc, err := g.ledger.GetAccount(ctx, accountID)
	if err != nil || acc == nil {
		return false
	}
	if strings.EqualFold(acc.TrdEnv, "REAL") {
		return !pol.RealRequireApproval
	}
	return pol.PaperAutoExecute
}

func (g *Gateway) SetClock(fn func() time.Time) {
	g.mu.Lock()
	if fn != nil {
		g.nowFn = fn
	}
	g.mu.Unlock()
}

func (g *Gateway) SetIntentTTL(d time.Duration) {
	g.mu.Lock()
	if d > 0 {
		g.intentTTL = d
	}
	g.mu.Unlock()
}

func (g *Gateway) SetFXRate(fromCur, toCur string, rate float64) {
	if rate <= 0 {
		return
	}
	k := strings.ToUpper(strings.TrimSpace(fromCur)) + "->" + strings.ToUpper(strings.TrimSpace(toCur))
	g.mu.Lock()
	g.fxRates[k] = rate
	g.mu.Unlock()
}

func (g *Gateway) FXRate(fromCur, toCur string) float64 {
	f := strings.ToUpper(strings.TrimSpace(fromCur))
	t := strings.ToUpper(strings.TrimSpace(toCur))
	if f == "" || t == "" || f == t {
		return 1.0
	}
	g.mu.RLock()
	rate, ok := g.fxRates[f+"->"+t]
	g.mu.RUnlock()
	if ok && rate > 0 {
		return rate
	}
	return 1.0
}

func (g *Gateway) RegisterAdapter(broker string, a BrokerAdapter) {
	g.mu.Lock()
	g.adapters[strings.ToLower(strings.TrimSpace(broker))] = a
	g.mu.Unlock()
}

func (g *Gateway) UnregisterAdapter(broker string) {
	g.mu.Lock()
	delete(g.adapters, strings.ToLower(strings.TrimSpace(broker)))
	g.mu.Unlock()
}

// ActiveStrategies returns the persisted concurrent strategy IDs configured per market.
func (g *Gateway) ActiveStrategies(ctx context.Context) map[market.Market][]string {
	return g.loadPersistedStrategies(ctx)
}

func (g *Gateway) SetHASafeMode(active bool, reason string) {
	g.mu.Lock()
	g.haSafeMode.Store(active)
	g.haSafeModeReason = strings.TrimSpace(reason)
	g.mu.Unlock()
}

func (g *Gateway) haSafeModeStatus() (bool, string) {
	g.mu.RLock()
	active := g.haSafeMode.Load()
	reason := g.haSafeModeReason
	g.mu.RUnlock()
	return active, reason
}

func (g *Gateway) SetMarketRegime(mkt market.Market, exp RegimeExposure) {
	g.mu.Lock()
	g.marketRegimes[mkt] = exp
	snap := make(map[market.Market]RegimeExposure, len(g.marketRegimes))
	for k, v := range g.marketRegimes {
		snap[k] = v
	}
	g.mu.Unlock()
	g.persistRiskState(riskKeyMarketRegimes, snap)
}

func (g *Gateway) SetSectorCrowding(sector string, pctile float64) {
	k := strings.ToUpper(strings.TrimSpace(sector))
	if k == "" {
		return
	}
	g.mu.Lock()
	g.sectorCrowding[k] = pctile
	snap := make(map[string]float64, len(g.sectorCrowding))
	for sk, sv := range g.sectorCrowding {
		snap[sk] = sv
	}
	g.mu.Unlock()
	g.persistRiskState(riskKeySectorCrowding, snap)
}

func (g *Gateway) RecordLossCooldown(symbol string, d time.Duration) {
	canon, _, _, err := market.NormalizeSymbol(symbol)
	if err != nil {
		canon = strings.ToUpper(strings.TrimSpace(symbol))
	}
	nowUnix := g.now().Unix()
	until := nowUnix + int64(d.Seconds())
	g.mu.Lock()
	g.lossCooldowns[canon] = until
	snap := make(map[string]int64, len(g.lossCooldowns))
	for sk, sv := range g.lossCooldowns {
		if sv > nowUnix {
			snap[sk] = sv
		}
	}
	g.mu.Unlock()
	g.persistRiskState(riskKeyLossCooldowns, snap)
}

// EvaluateExits runs KHunter fixed/ADX-elastic/stale exit rules against open positions of accountID.
func (g *Gateway) EvaluateExits(ctx context.Context, accountID string, prices, highWater map[string]float64, adx float64) ([]ExitDecision, error) {
	if g.ledger == nil {
		return nil, fmt.Errorf("ledger repo unavailable")
	}
	positions, err := g.ledger.ListPositions(ctx, accountID)
	if err != nil {
		return nil, err
	}
	g.mu.RLock()
	cfg := g.exitCfg
	g.mu.RUnlock()
	now := g.now()
	out := make([]ExitDecision, 0, len(positions))
	for _, pos := range positions {
		px := prices[pos.Symbol]
		hw := highWater[pos.Symbol]
		out = append(out, EvaluatePositionExit(pos, px, hw, adx, now, cfg))
	}
	return out, nil
}

func (g *Gateway) IsHASafeMode() bool {
	return g.haSafeMode.Load()
}

func (g *Gateway) Bars() *market.BarStore        { return g.bars }
func (g *Gateway) Freshness() *market.FreshnessGuard { return g.freshness }
func (g *Gateway) Ledger() *ledger.Repo          { return g.ledger }
func (g *Gateway) Calendar() *market.Calendar    { return g.cal }

// HasAdapter reports whether an external broker adapter is currently registered and active.
func (g *Gateway) HasAdapter(broker string) bool {
	if g == nil {
		return false
	}
	g.mu.RLock()
	_, ok := g.adapters[strings.ToLower(strings.TrimSpace(broker))]
	g.mu.RUnlock()
	return ok
}

// AccountForMarket resolves the default execution account for one market, routing CN to cn_qmt when QMT is enabled.
func (g *Gateway) AccountForMarket(mkt market.Market) string {
	switch mkt {
	case market.MarketCN:
		if g.HasAdapter("qmt") {
			return "cn_qmt"
		}
		return "cn_shadow"
	case market.MarketHK, market.MarketUS:
		return "futu_sim"
	case market.MarketCrypto:
		return "okx_paper"
	default:
		return "futu_sim"
	}
}

// LoadPolicy loads the current RiskPolicy with safe defaults when Service is unset.
func (g *Gateway) LoadPolicy(ctx context.Context) RiskPolicy {
	if g != nil && g.service != nil {
		return g.service.LoadPolicy(ctx)
	}
	return DefaultRiskPolicy()
}

// hkexTickSize returns the standard HKEX minimum spread tick size for a stock price.
func hkexTickSize(price float64) float64 {
	switch {
	case price <= 0.25:
		return 0.001
	case price <= 0.5:
		return 0.005
	case price <= 10:
		return 0.01
	case price <= 20:
		return 0.02
	case price <= 100:
		return 0.05
	case price <= 200:
		return 0.1
	case price <= 500:
		return 0.2
	case price <= 1000:
		return 0.5
	case price <= 2000:
		return 1.0
	case price <= 5000:
		return 2.0
	default:
		return 5.0
	}
}

func adaptiveCryptoStep(price float64) float64 {
	if price <= 0 {
		return 0.01
	}
	switch {
	case price >= 1000:
		return 0.1
	case price >= 1:
		return 0.01
	case price >= 0.01:
		return 0.0001
	case price >= 0.0001:
		return 0.000001
	default:
		return 0.00000001
	}
}

func roundToPriceStep(price, step float64, mkt market.Market) float64 {
	if price <= 0 {
		return price
	}
	switch mkt {
	case market.MarketHK:
		// HKEX tick size depends strictly on current price tier, even for seeded symbols.
		step = hkexTickSize(price)
	case market.MarketCN, market.MarketUS:
		if step <= 0 {
			step = 0.01
		}
	case market.MarketCrypto:
		if step <= 0 || price < step*5 {
			step = adaptiveCryptoStep(price)
		}
	default:
		if step <= 0 {
			return price
		}
	}
	rounded := math.Round(price/step) * step
	// Trim IEEE 754 binary artifacts (e.g. 60.49000000000001 -> 60.49).
	decimals := 0
	s := fmt.Sprintf("%.8f", step)
	s = strings.TrimRight(s, "0")
	if idx := strings.IndexByte(s, '.'); idx >= 0 {
		decimals = len(s) - idx - 1
	}
	scale := math.Pow10(decimals)
	return math.Round(rounded*scale) / scale
}

// IngestBars validates raw unadjusted 1m bars, stores them in RAM ring buffer only,
// and refreshes per-market liveness timestamps independently.
func (g *Gateway) IngestBars(bars []market.Bar) (int, error) {
	if len(bars) == 0 {
		return 0, nil
	}
	latestByMkt := make(map[market.Market]struct {
		sym string
		ts  time.Time
	})
	accepted := 0
	for _, b := range bars {
		if b.Adjusted {
			return accepted, fmt.Errorf("bar for %s is pre-adjusted; raw unadjusted OHLCV required", b.Symbol)
		}
		canon, mkt, _, err := market.NormalizeSymbol(b.Symbol)
		if err != nil {
			return accepted, err
		}
		b.Symbol = canon
		if strings.TrimSpace(b.Timeframe) == "" {
			b.Timeframe = "1m"
		}
		if err := g.bars.IngestBar(b); err != nil {
			return accepted, err
		}
		ts := time.UnixMilli(b.CloseTimeMS).UTC()
		cur, ok := latestByMkt[mkt]
		if !ok || ts.After(cur.ts) {
			latestByMkt[mkt] = struct {
				sym string
				ts  time.Time
			}{sym: canon, ts: ts}
		}
		accepted++
	}
	for mkt, info := range latestByMkt {
		g.freshness.RecordTick(mkt, info.sym, info.ts)
	}
	return accepted, nil
}

func (g *Gateway) now() time.Time {
	g.mu.RLock()
	fn := g.nowFn
	g.mu.RUnlock()
	return fn()
}

func (g *Gateway) checkPolicyAndAdapterEnv(ctx context.Context, acc *ledger.Account) error {
	pol := DefaultRiskPolicy()
	if g.service != nil {
		pol = g.service.LoadPolicy(ctx)
	}
	if pol.DryRunOnly && strings.EqualFold(acc.TrdEnv, "REAL") {
		return fmt.Errorf("%w: account %s is configured as REAL while DryRunOnly=true", ErrTrdEnvMismatch, acc.AccountID)
	}

	g.mu.RLock()
	ad := g.adapters[strings.ToLower(acc.Broker)]
	g.mu.RUnlock()
	if ad != nil {
		dryRun, trdEnv, err := ad.LiveMode(ctx)
		if err != nil {
			return fmt.Errorf("%w: verify adapter %s mode failed: %v", ErrTrdEnvMismatch, ad.Name(), err)
		}
		if pol.DryRunOnly && (!dryRun || strings.EqualFold(trdEnv, "REAL")) {
			return fmt.Errorf("%w: adapter %s running dryRun=%v trdEnv=%s while DryRunOnly=true",
				ErrTrdEnvMismatch, ad.Name(), dryRun, trdEnv)
		}
	}
	return nil
}

// ProposeIntent runs all Phase 0 pre-trade safety gates, computes lot-rounded sizing,
// persists an idempotent PENDING intent with 5m TTL, and records a tamper-evident audit entry.
func (g *Gateway) ProposeIntent(ctx context.Context, req ProposeRequest) (ledger.OrderIntent, error) {
	if g.ledger == nil {
		return ledger.OrderIntent{}, fmt.Errorf("ledger repo unavailable")
	}
	canonSym, mkt, code, err := market.NormalizeSymbol(req.Symbol)
	if err != nil {
		return ledger.OrderIntent{}, err
	}
	side := strings.ToUpper(strings.TrimSpace(req.Side))
	if side != "BUY" && side != "SELL" {
		return ledger.OrderIntent{}, fmt.Errorf("invalid side %q (want BUY|SELL)", req.Side)
	}
	if req.RefPrice <= 0 {
		return ledger.OrderIntent{}, fmt.Errorf("ref_price must be positive")
	}

	acc, err := g.ledger.GetAccount(ctx, req.AccountID)
	if err != nil {
		return ledger.OrderIntent{}, err
	}
	if acc == nil {
		return ledger.OrderIntent{}, fmt.Errorf("account %q not found", req.AccountID)
	}

	isEmergencySell := side == "SELL" && req.IsEmergencyExit
	pol := DefaultRiskPolicy()
	if g.service != nil {
		pol = g.service.LoadPolicy(ctx)
	}
	if pol.KillSwitchActive && !isEmergencySell {
		return ledger.OrderIntent{}, ErrKillSwitchActive
	}
	if side == "BUY" {
		if safe, reason := g.haSafeModeStatus(); safe {
			return ledger.OrderIntent{}, fmt.Errorf("%w (%s)", ErrHASafeModeActive, reason)
		}
	}
	if acc.ReconcileFrozen && !isEmergencySell {
		return ledger.OrderIntent{}, fmt.Errorf("%w: %s", ErrAccountFrozen, acc.FrozenReason)
	}

	// Phase 3 Orthogonal BUY risk gates: loss cooldown, sector crowding, and market ADX regime cap.
	if side == "BUY" {
		nowUnix := g.now().Unix()
		g.mu.RLock()
		coolUntil := g.lossCooldowns[canonSym]
		crowdPct, hasCrowd := g.sectorCrowding[strings.ToUpper(strings.TrimSpace(req.Sector))]
		reg, hasRegime := g.marketRegimes[mkt]
		g.mu.RUnlock()
		if coolUntil > nowUnix {
			return ledger.OrderIntent{}, fmt.Errorf("%w until %s", ErrLossCooldown, time.Unix(coolUntil, 0).UTC().Format("2006-01-02"))
		}
		if hasCrowd {
			if cd := EvaluateSectorCrowding(req.Sector, crowdPct); cd.BlockBuy {
				return ledger.OrderIntent{}, fmt.Errorf("%w (%s pctile=%.1f)", ErrSectorCrowded, cd.Sector, cd.Percentile)
			}
		}
		if hasRegime && acc.Equity > 0 {
			investedRatio := math.Max(0, (acc.Equity-acc.Cash)/acc.Equity)
			if reg.MaxExposurePct <= 0 || investedRatio >= reg.MaxExposurePct {
				return ledger.OrderIntent{}, fmt.Errorf("%w: regime=%s cap=%.0f%% current=%.0f%%",
					ErrRegimeExposureCap, reg.Regime, reg.MaxExposurePct*100, investedRatio*100)
			}
		}
	}

	intentMode := strings.ToUpper(strings.TrimSpace(acc.TrdEnv))
	if intentMode == "REAL" {
		intentMode = "LIVE"
	} else if intentMode == "" {
		intentMode = "SIMULATE"
	}
	// Single-market freshness check (REAL always hard-blocks; SIMULATE allows off-hours/explicit offline drill).
	if !isEmergencySell {
		if err := g.freshness.CheckOpenAndFresh(mkt); err != nil {
			if strings.EqualFold(acc.TrdEnv, "REAL") {
				return ledger.OrderIntent{}, err
			}
			if errors.Is(err, market.ErrMarketClosed) || req.AllowOfflineSim {
				intentMode = "OFFLINE_SIM"
				if req.RefPrice <= 0 && g.bars != nil {
					if b, ok := g.bars.LatestBar(canonSym); ok && b.Close > 0 {
						req.RefPrice = b.Close
					}
				}
			} else {
				return ledger.OrderIntent{}, err
			}
		}
	}

	if err := g.checkPolicyAndAdapterEnv(ctx, acc); err != nil {
		return ledger.OrderIntent{}, err
	}

	inst, err := g.ledger.GetInstrument(ctx, canonSym)
	if err != nil {
		return ledger.OrderIntent{}, err
	}
	if inst == nil {
		defaultLot := 1.0
		switch mkt {
		case market.MarketCN:
			defaultLot = 100.0
		case market.MarketHK:
			if side == "BUY" {
				return ledger.OrderIntent{}, fmt.Errorf("%w: %s (register real HK board lot in q_instruments first)", ErrInstrumentMetadataRequired, canonSym)
			}
		case market.MarketUS:
			defaultLot = 1.0
		case market.MarketCrypto:
			defaultLot = 0.001
		}
		inst = &market.Instrument{
			Symbol:    canonSym,
			Market:    mkt,
			Code:      code,
			LotSize:   defaultLot,
			PriceStep: 0.01,
			Currency:  market.DefaultCurrency(mkt),
		}
	}

	pos, err := g.ledger.GetPosition(ctx, acc.AccountID, canonSym)
	if err != nil {
		return ledger.OrderIntent{}, err
	}
	if side == "BUY" && pos != nil && pos.Side == "SHORT" && pos.Qty > 0 {
		return ledger.OrderIntent{}, fmt.Errorf("%w: existing SHORT qty=%.4f on %s", ErrReverseConflict, pos.Qty, canonSym)
	}

	now := g.now()
	curDay := g.cal.TradingDayKey(mkt, now.UTC())
	if mkt == market.MarketCN {
		openedDay := ""
		if pos != nil {
			openedDay = pos.OpenedDayKey
		}
		if err := CheckCNTradingRules(canonSym, side, openedDay, curDay, req.PrevClose, req.RefPrice, req.IsST); err != nil {
			return ledger.OrderIntent{}, err
		}
	}

	if mkt == market.MarketUS {
		equityUSD := acc.Equity * g.FXRate(acc.BaseCurrency, "USD")
		// Look back 7 calendar days (~5 business days) for rolling PDT counter.
		minDay := g.cal.TradingDayKey(market.MarketUS, now.UTC().Add(-7*24*time.Hour))
		usedPDT, _ := g.ledger.CountPDTWindow(ctx, acc.AccountID, minDay)
		isClosingSameDay := side == "SELL" && pos != nil && pos.OpenedDayKey == curDay
		if side == "BUY" || isClosingSameDay {
			if err := CheckUSPDT(equityUSD, usedPDT, req.IsEmergencyExit); err != nil {
				return ledger.OrderIntent{}, err
			}
		}
	}

	maxSlip := req.MaxSlippagePct
	if maxSlip <= 0 || maxSlip > 5.0 {
		maxSlip = 1.0
	}

	var qty, riskBase, riskPct, stopLoss float64
	if side == "BUY" {
		fx := g.FXRate(inst.Currency, acc.BaseCurrency)
		sz, err := ComputePositionSize(SizingInput{
			AccountEquityBase: acc.Equity,
			AvailableCashBase: acc.Cash,
			FXToBase:          fx,
			EntryPrice:        req.RefPrice,
			StopLoss:          req.StopLoss,
			ATR:               req.ATR,
			ATRMult:           2.0,
			MaxRiskPct:        req.MaxRiskPct,
			LotSize:           inst.LotSize,
			MinOrderNotional:  inst.MinOrderNotional,
		})
		if err != nil {
			return ledger.OrderIntent{}, err
		}
		qty = sz.Qty
		g.mu.RLock()
		reg, hasRegime := g.marketRegimes[mkt]
		g.mu.RUnlock()
		if hasRegime && acc.Equity > 0 {
			incomingNotional := qty * req.RefPrice * fx
			projectedRatio := math.Max(0, (acc.Equity-acc.Cash+incomingNotional)/acc.Equity)
			if reg.MaxExposurePct <= 0 || projectedRatio > reg.MaxExposurePct {
				return ledger.OrderIntent{}, fmt.Errorf("%w: regime=%s cap=%.0f%% projected=%.0f%%",
					ErrRegimeExposureCap, reg.Regime, reg.MaxExposurePct*100, projectedRatio*100)
			}
		}
		stopLoss = sz.StopLoss
		riskBase = sz.RiskAmountBase
		riskPct = sz.RiskPct
	} else {
		if pos == nil || pos.Qty <= 0 {
			return ledger.OrderIntent{}, fmt.Errorf("no open position to sell on %s", canonSym)
		}
		qty = req.Qty
		if qty <= 0 || qty > pos.Qty {
			qty = pos.Qty
		}
	}

	limitPrice := req.RefPrice * 1.003
	if side == "SELL" {
		limitPrice = req.RefPrice * 0.997
	}
	limitPrice = roundToPriceStep(limitPrice, inst.PriceStep, mkt)

	intentID := strings.TrimSpace(req.IntentID)
	if intentID == "" {
		intentID = randomIntentID()
	}

	g.mu.RLock()
	ttl := g.intentTTL
	g.mu.RUnlock()

	intent := ledger.OrderIntent{
		IntentID:       intentID,
		AccountID:      acc.AccountID,
		Symbol:         canonSym,
		Market:         mkt,
		Side:           side,
		Qty:            qty,
		RefPrice:       req.RefPrice,
		LimitPrice:     limitPrice,
		StopLoss:       stopLoss,
		MaxSlippagePct: maxSlip,
		ExpectedTrdEnv: acc.TrdEnv,
		RiskAmountBase: riskBase,
		RiskPct:        riskPct,
		Status:          "PENDING",
		IsEmergencyExit: isEmergencySell,
		Mode:            intentMode,
		Rationale:       strings.TrimSpace(req.Rationale),
		ExpiresAt:      now.Add(ttl).Unix(),
		CreatedAt:      now.Unix(),
		UpdatedAt:      now.Unix(),
	}
	saved, created, err := g.ledger.CreateOrderIntent(ctx, intent)
	if err != nil {
		return ledger.OrderIntent{}, err
	}
	if created {
		_, _ = g.ledger.AppendAudit(ctx, "intent_proposed", "quant-gateway", saved)
	}
	return saved, nil
}

// ApproveIntent enforces TTL expiration, slippage bounds, HA-SafeMode, and TrdEnv before execution.
func (g *Gateway) ApproveIntent(ctx context.Context, intentID string, currentPrice float64, actor string) (ledger.OrderIntent, error) {
	if g.ledger == nil {
		return ledger.OrderIntent{}, fmt.Errorf("ledger repo unavailable")
	}
	intent, err := g.ledger.GetOrderIntent(ctx, intentID)
	if err != nil {
		return ledger.OrderIntent{}, err
	}
	if intent == nil {
		return ledger.OrderIntent{}, fmt.Errorf("intent %q not found", intentID)
	}
	if intent.Status != "PENDING" {
		return *intent, fmt.Errorf("intent %q already in status %s", intentID, intent.Status)
	}

	now := g.now()
	if now.Unix() > intent.ExpiresAt {
		_, _ = g.ledger.UpdateOrderIntentStatus(ctx, intentID, "PENDING", "EXPIRED", "审批已超过 TTL 过期", 0)
		_, _ = g.ledger.AppendAudit(ctx, "intent_expired", actor, map[string]any{"intent_id": intentID})
		updated, _ := g.ledger.GetOrderIntent(ctx, intentID)
		if updated != nil {
			return *updated, ErrIntentExpired
		}
		return *intent, ErrIntentExpired
	}

	isEmergencySell := intent.Side == "SELL" && intent.IsEmergencyExit
	pol := DefaultRiskPolicy()
	if g.service != nil {
		pol = g.service.LoadPolicy(ctx)
	}
	if pol.KillSwitchActive && !isEmergencySell {
		return *intent, ErrKillSwitchActive
	}
	if intent.Side == "BUY" {
		if safe, reason := g.haSafeModeStatus(); safe {
			return *intent, fmt.Errorf("%w (%s)", ErrHASafeModeActive, reason)
		}
	}

	acc, err := g.ledger.GetAccount(ctx, intent.AccountID)
	if err != nil || acc == nil {
		return *intent, fmt.Errorf("account %q unavailable", intent.AccountID)
	}
	if acc.ReconcileFrozen && !isEmergencySell {
		return *intent, fmt.Errorf("%w: %s", ErrAccountFrozen, acc.FrozenReason)
	}
	if intent.ExpectedTrdEnv != "" && !strings.EqualFold(intent.ExpectedTrdEnv, acc.TrdEnv) {
		return *intent, fmt.Errorf("%w: intent expects=%s account=%s", ErrTrdEnvMismatch, intent.ExpectedTrdEnv, acc.TrdEnv)
	}
	if err := g.checkPolicyAndAdapterEnv(ctx, acc); err != nil {
		return *intent, err
	}

	// In REAL trading mode, ignore caller-supplied currentPrice so freshness checks can never be bypassed.
	// Secondary risk re-checks + PENDING->APPROVED transition serialized by approveMu
	// to prevent concurrent approvals from bypassing exposure/PDT caps.
	g.approveMu.Lock()
	defer g.approveMu.Unlock()

	if strings.EqualFold(acc.TrdEnv, "REAL") && !strings.EqualFold(intent.Mode, "OFFLINE_SIM") {
		currentPrice = 0
	}
	if currentPrice <= 0 {
		maxAge := market.DefaultStockFreshTTL
		if intent.Market == market.MarketCrypto {
			maxAge = market.DefaultCryptoFreshTTL
		}
		if g.freshness != nil {
			maxAge = g.freshness.TTLFor(intent.Market)
		}
		var bar market.Bar
		var hasBar bool
		if g.bars != nil {
			bar, hasBar = g.bars.LatestBar(intent.Symbol)
		}
		if hasBar && bar.Close > 0 {
			age := now.Sub(time.UnixMilli(bar.CloseTimeMS))
			if age <= maxAge {
				currentPrice = bar.Close
			} else if strings.EqualFold(acc.TrdEnv, "REAL") {
				return *intent, fmt.Errorf("%w: %s bar age=%ds > %ds",
					ErrMarketPriceStale, intent.Symbol, int64(age.Seconds()), int64(maxAge.Seconds()))
			} else {
				currentPrice = intent.RefPrice
			}
		} else if strings.EqualFold(acc.TrdEnv, "REAL") {
			return *intent, fmt.Errorf("%w: no live 1m bar for %s", ErrMarketPriceStale, intent.Symbol)
		} else {
			currentPrice = intent.RefPrice
		}
	}
	driftPct := math.Abs(currentPrice-intent.RefPrice) / intent.RefPrice * 100.0
	if driftPct > intent.MaxSlippagePct {
		reason := fmt.Sprintf("现价 %.4f 相对意图价 %.4f 偏离 %.2f%% > 阈值 %.2f%%",
			currentPrice, intent.RefPrice, driftPct, intent.MaxSlippagePct)
		_, _ = g.ledger.UpdateOrderIntentStatus(ctx, intentID, "PENDING", "REJECTED", reason, 0)
		_, _ = g.ledger.AppendAudit(ctx, "intent_slippage_rejected", actor, map[string]any{"intent_id": intentID, "reason": reason})
		updated, _ := g.ledger.GetOrderIntent(ctx, intentID)
		if updated != nil {
			return *updated, fmt.Errorf("%w: %s", ErrSlippageExceeded, reason)
		}
		return *intent, ErrSlippageExceeded
	}

	// Reload account inside approveMu so cash/equity reflect any prior concurrent fill.
	if freshAcc, aerr := g.ledger.GetAccount(ctx, intent.AccountID); aerr == nil && freshAcc != nil {
		acc = freshAcc
	}
	curDay := g.cal.TradingDayKey(intent.Market, now.UTC())
	pos, _ := g.ledger.GetPosition(ctx, acc.AccountID, intent.Symbol)
	if intent.Side == "BUY" {
		g.mu.RLock()
		coolUntil := g.lossCooldowns[intent.Symbol]
		reg, hasRegime := g.marketRegimes[intent.Market]
		g.mu.RUnlock()
		if coolUntil > now.Unix() {
			return *intent, fmt.Errorf("%w until %s", ErrLossCooldown, time.Unix(coolUntil, 0).UTC().Format("2006-01-02"))
		}
		if hasRegime && acc.Equity > 0 {
			incomingNotional := intent.Qty * currentPrice * g.FXRate(market.DefaultCurrency(intent.Market), acc.BaseCurrency)
			projectedRatio := math.Max(0, (acc.Equity-acc.Cash+incomingNotional)/acc.Equity)
			if reg.MaxExposurePct <= 0 || projectedRatio > reg.MaxExposurePct {
				return *intent, fmt.Errorf("%w: regime=%s cap=%.0f%% projected=%.0f%%",
					ErrRegimeExposureCap, reg.Regime, reg.MaxExposurePct*100, projectedRatio*100)
			}
		}
	}
	if intent.Market == market.MarketCN {
		openedDay := ""
		if pos != nil {
			openedDay = pos.OpenedDayKey
		}
		prevClose := 0.0
		if g.bars != nil {
			if d1, derr := g.bars.Synthesize(intent.Symbol, "1d"); derr == nil && len(d1) >= 2 {
				prevClose = d1[len(d1)-2].Close
			}
		}
		if rerr := CheckCNTradingRules(intent.Symbol, intent.Side, openedDay, curDay, prevClose, currentPrice, false); rerr != nil {
			return *intent, rerr
		}
	}
	if intent.Market == market.MarketUS && !isEmergencySell {
		isClosingSameDay := intent.Side == "SELL" && pos != nil && pos.OpenedDayKey == curDay
		if intent.Side == "BUY" || isClosingSameDay {
			equityUSD := acc.Equity * g.FXRate(acc.BaseCurrency, "USD")
			minDay := g.cal.TradingDayKey(market.MarketUS, now.UTC().Add(-7*24*time.Hour))
			usedPDT, _ := g.ledger.CountPDTWindow(ctx, acc.AccountID, minDay)
			if perr := CheckUSPDT(equityUSD, usedPDT, intent.IsEmergencyExit); perr != nil {
				return *intent, perr
			}
		}
	}

	rawLimit := currentPrice * 1.002
	if intent.Side == "SELL" {
		rawLimit = currentPrice * 0.998
	}
	var priceStep float64
	if inst, ierr := g.ledger.GetInstrument(ctx, intent.Symbol); ierr == nil && inst != nil {
		priceStep = inst.PriceStep
	}
	execLimit := roundToPriceStep(rawLimit, priceStep, intent.Market)
	ok, err := g.ledger.UpdateOrderIntentStatus(ctx, intentID, "PENDING", "APPROVED", "", execLimit)
	if err != nil || !ok {
		return *intent, fmt.Errorf("failed to transition intent %s to APPROVED", intentID)
	}
	intent.Status = "APPROVED"
	intent.LimitPrice = execLimit

	g.mu.RLock()
	ad := g.adapters[strings.ToLower(acc.Broker)]
	g.mu.RUnlock()
	if ad != nil {
		brokerID, serr := ad.SubmitLimitOrder(ctx, *intent)
		if serr != nil {
			_, _ = g.ledger.UpdateOrderIntentStatus(ctx, intentID, "APPROVED", "REJECTED", serr.Error(), 0)
			_, _ = g.ledger.AppendAudit(ctx, "intent_submit_failed", actor, map[string]any{"intent_id": intentID, "error": serr.Error()})
			return *intent, serr
		}
		_, _ = g.ledger.UpdateOrderIntentExecution(ctx, intentID, "APPROVED", "SUBMITTED", brokerID, 0, 0, "")
		intent.Status = "SUBMITTED"
		intent.BrokerOrderID = brokerID
		_, _ = g.ledger.AppendAudit(ctx, "intent_submitted", actor, map[string]any{"intent_id": intentID, "broker_order_id": brokerID})
		// Best-effort immediate fill poll so instant simulated fills sync local positions immediately.
		_ = g.syncSingleOrderIntent(ctx, acc.AccountID, *intent, ad, now)
	} else {
		// Shadow execution update for simulated accounts without an external sidecar
		brk := strings.ToLower(strings.TrimSpace(acc.Broker))
		if brk != "shadow" && brk != "okx_shadow" {
			diag.Record(diag.Entry{
				Level:     diag.LevelWarn,
				Source:    diag.SourceServer,
				Module:    "gateway",
				Code:      "ADAPTER_FALLBACK_SHADOW",
				Symbol:    intent.Symbol,
				AccountID: acc.AccountID,
				Detail:    fmt.Sprintf("broker %q has no registered adapter; falling back to local shadow fill", acc.Broker),
			})
		}
		if ferr := g.applyFillDelta(ctx, acc.AccountID, intent, intent.Qty, currentPrice, -1, now); ferr != nil {
			_, _ = g.ledger.UpdateOrderIntentStatus(ctx, intentID, "APPROVED", "REJECTED", ferr.Error(), 0)
			_, _ = g.ledger.AppendAudit(ctx, "intent_shadow_fill_failed", actor, map[string]any{"intent_id": intentID, "error": ferr.Error()})
			return *intent, ferr
		}
		_, _ = g.ledger.UpdateOrderIntentExecution(ctx, intentID, "APPROVED", "FILLED", "", intent.Qty, currentPrice, "")
		intent.Status = "FILLED"
		intent.FilledQty = intent.Qty
		intent.AvgFillPrice = currentPrice
		_, _ = g.ledger.AppendAudit(ctx, "intent_shadow_filled", actor, map[string]any{"intent_id": intentID, "fill_price": currentPrice})
	}
	updated, _ := g.ledger.GetOrderIntent(ctx, intentID)
	if updated != nil {
		return *updated, nil
	}
	return *intent, nil
}

// SyncPendingOrders polls external sidecar execution status for SUBMITTED / PARTIALLY_FILLED intents
// and applies incremental fills to local q_positions and q_accounts before reconciliation.
func (g *Gateway) SyncPendingOrders(ctx context.Context, accountID string, ad BrokerAdapter) error {
	if g.ledger == nil || ad == nil {
		return nil
	}
	intents, err := g.ledger.ListOrderIntentsByStatuses(ctx, accountID, []string{"SUBMITTED", "PARTIALLY_FILLED"}, 100)
	if err != nil {
		return err
	}
	now := g.now()
	var firstErr error
	for _, it := range intents {
		if err := g.syncSingleOrderIntent(ctx, accountID, it, ad, now); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (g *Gateway) syncSingleOrderIntent(ctx context.Context, accountID string, it ledger.OrderIntent, ad BrokerAdapter, now time.Time) error {
	if strings.TrimSpace(it.BrokerOrderID) == "" {
		return nil
	}
	st, err := ad.FetchOrderStatus(ctx, it.BrokerOrderID)
	if err != nil {
		return err
	}
	normStatus := strings.ToUpper(strings.TrimSpace(st.Status))
	if normStatus == "" {
		normStatus = it.Status
	}
	fillPrice := st.AvgFillPrice
	if fillPrice <= 0 {
		fillPrice = it.LimitPrice
	}
	if fillPrice <= 0 {
		fillPrice = it.RefPrice
	}
	deltaQty := st.FilledQty - it.FilledQty
	if deltaQty > 1e-8 {
		feeOverride := -1.0
		if st.Fee >= 0 && st.FilledQty > 0 && it.FilledQty == 0 {
			feeOverride = st.Fee
		}
		if ferr := g.applyFillDelta(ctx, accountID, &it, deltaQty, fillPrice, feeOverride, now); ferr != nil {
			return ferr
		}
	}
	finalQty := st.FilledQty
	if finalQty < it.FilledQty {
		finalQty = it.FilledQty
	}
	finalPrice := st.AvgFillPrice
	if finalPrice <= 0 {
		finalPrice = it.AvgFillPrice
	}
	if normStatus != it.Status || math.Abs(finalQty-it.FilledQty) > 1e-8 || strings.TrimSpace(st.RejectReason) != it.RejectReason {
		_, err = g.ledger.UpdateOrderIntentExecution(ctx, it.IntentID, "", normStatus, it.BrokerOrderID, finalQty, finalPrice, st.RejectReason)
		if err != nil {
			return err
		}
		_, _ = g.ledger.AppendAudit(ctx, "intent_broker_synced", "reconciler", map[string]any{
			"intent_id":       it.IntentID,
			"broker_order_id": it.BrokerOrderID,
			"status":          normStatus,
			"filled_qty":      finalQty,
			"avg_fill_price":  finalPrice,
		})
	}
	return nil
}

// applyFillDelta serializes per-account cash/equity/position updates and rejects BUY overdrafts.
func (g *Gateway) applyFillDelta(ctx context.Context, accountID string, intent *ledger.OrderIntent, deltaQty, fillPrice, feeOverride float64, now time.Time) error {
	if deltaQty <= 0 {
		return nil
	}
	g.fillMu.Lock()
	defer g.fillMu.Unlock()

	acc, err := g.ledger.GetAccount(ctx, accountID)
	if err != nil || acc == nil {
		return fmt.Errorf("account %q unavailable", accountID)
	}
	inst, _ := g.ledger.GetInstrument(ctx, intent.Symbol)
	instrCur := market.DefaultCurrency(intent.Market)
	if inst != nil && inst.Currency != "" {
		instrCur = inst.Currency
	}
	fx := g.FXRate(instrCur, acc.BaseCurrency)
	notionalBase := deltaQty * fillPrice * fx
	feeBase := feeOverride
	if feeBase < 0 {
		feeBase = ledger.EstimateTradeFee(intent.Market, intent.Side, notionalBase)
	}
	dayKey := g.cal.TradingDayKey(intent.Market, now.UTC())

	pos, err := g.ledger.GetPosition(ctx, acc.AccountID, intent.Symbol)
	if err != nil {
		return err
	}
	if intent.Side == "BUY" {
		required := notionalBase + feeBase
		if acc.Cash+1e-6 < required {
			return fmt.Errorf("%w: need=%.2f cash=%.2f", ErrInsufficientCash, required, acc.Cash)
		}
		acc.Cash = math.Max(0, acc.Cash-required)
		acc.Equity = math.Max(0, acc.Equity-feeBase)
		newQty := deltaQty
		newAvg := fillPrice
		openedDay := dayKey
		if pos != nil && pos.Qty > 0 {
			newQty = pos.Qty + deltaQty
			newAvg = (pos.Qty*pos.AvgCost + deltaQty*fillPrice) / newQty
			if pos.OpenedDayKey != "" {
				openedDay = pos.OpenedDayKey
			}
		}
		if err := g.ledger.UpsertPosition(ctx, ledger.Position{
			AccountID:    acc.AccountID,
			Symbol:       intent.Symbol,
			Market:       intent.Market,
			Side:         "LONG",
			Qty:          newQty,
			AvgCost:      newAvg,
			StopLoss:     intent.StopLoss,
			OpenedDayKey: openedDay,
			UpdatedAt:    now.Unix(),
		}); err != nil {
			return err
		}
	} else if pos != nil && pos.Qty > 0 {
		closedQty := math.Min(deltaQty, pos.Qty)
		closedNotionalBase := closedQty * fillPrice * fx
		closedFeeBase := feeOverride
		if closedFeeBase < 0 {
			closedFeeBase = ledger.EstimateTradeFee(intent.Market, intent.Side, closedNotionalBase)
		}
		if intent.Market == market.MarketUS && pos.OpenedDayKey == dayKey {
			_ = g.ledger.RecordPDTEvent(ctx, acc.AccountID, intent.Symbol, dayKey)
		}
		rem := pos.Qty - closedQty
		if rem < 1e-8 {
			rem = 0
		}
		acc.Cash += math.Max(0, closedNotionalBase-closedFeeBase)
		pnlBase := (fillPrice-pos.AvgCost)*closedQty*fx - closedFeeBase
		acc.Equity += pnlBase
		if err := g.ledger.UpsertPosition(ctx, ledger.Position{
			AccountID:    acc.AccountID,
			Symbol:       intent.Symbol,
			Market:       intent.Market,
			Side:         "LONG",
			Qty:          rem,
			AvgCost:      pos.AvgCost,
			StopLoss:     pos.StopLoss,
			OpenedDayKey: pos.OpenedDayKey,
			UpdatedAt:    now.Unix(),
		}); err != nil {
			return err
		}
		acc.UpdatedAt = now.Unix()
		if err := g.ledger.UpsertAccount(ctx, *acc); err != nil {
			return err
		}
		// Only record closedStats after DB commits succeed, normalize PnL to USD, and count full closures once.
		pnlUSD := pnlBase * g.FXRate(acc.BaseCurrency, "USD")
		g.mu.Lock()
		if rem == 0 {
			g.closedStats.ClosedTrades++
			if pnlBase >= 0 {
				g.closedStats.WinTrades++
			} else {
				g.closedStats.LossTrades++
			}
			if g.closedStats.ClosedTrades > 0 {
				g.closedStats.WinRatePct = math.Round(float64(g.closedStats.WinTrades)/float64(g.closedStats.ClosedTrades)*1000) / 10
			}
		}
		g.closedStats.RealizedPnL = math.Round((g.closedStats.RealizedPnL+pnlUSD)*100) / 100
		csSnap := g.closedStats
		g.mu.Unlock()
		g.persistRiskState(riskKeyClosedStats, csSnap)
		if pnlBase < 0 {
			g.mu.RLock()
			cdDays := g.exitCfg.LossCooldownDays
			g.mu.RUnlock()
			if cdDays > 0 {
				g.RecordLossCooldown(intent.Symbol, time.Duration(cdDays)*24*time.Hour)
			}
		}
		return nil
	}
	acc.UpdatedAt = now.Unix()
	return g.ledger.UpsertAccount(ctx, *acc)
}

func (g *Gateway) RejectIntent(ctx context.Context, intentID, reason, actor string) (ledger.OrderIntent, error) {
	if g.ledger == nil {
		return ledger.OrderIntent{}, fmt.Errorf("ledger repo unavailable")
	}
	ok, err := g.ledger.UpdateOrderIntentStatus(ctx, intentID, "PENDING", "REJECTED", strings.TrimSpace(reason), 0)
	if err != nil {
		return ledger.OrderIntent{}, err
	}
	if ok {
		_, _ = g.ledger.AppendAudit(ctx, "intent_rejected", actor, map[string]any{"intent_id": intentID, "reason": reason})
	}
	it, err := g.ledger.GetOrderIntent(ctx, intentID)
	if err != nil || it == nil {
		return ledger.OrderIntent{}, fmt.Errorf("intent %q not found", intentID)
	}
	return *it, nil
}

// EngageGlobalKillSwitch activates Kill-Switch, cancels open orders across all registered adapters,
// expires pending intents, and logs an audit entry.
func (g *Gateway) EngageGlobalKillSwitch(ctx context.Context, actor string) error {
	var errs []string
	if g.service != nil {
		if _, err := g.service.SetKillSwitch(ctx, true); err != nil {
			errs = append(errs, err.Error())
		}
	}
	g.mu.RLock()
	ads := make([]BrokerAdapter, 0, len(g.adapters))
	for _, a := range g.adapters {
		ads = append(ads, a)
	}
	g.mu.RUnlock()
	for _, a := range ads {
		if err := a.CancelAllOrders(ctx); err != nil {
			errs = append(errs, a.Name()+": "+err.Error())
		}
	}
	if g.ledger != nil {
		if pending, err := g.ledger.ListOrderIntents(ctx, "PENDING", 200); err == nil {
			for _, p := range pending {
				_, _ = g.ledger.UpdateOrderIntentStatus(ctx, p.IntentID, "PENDING", "EXPIRED", "Kill-Switch 全局熔断触发作废", 0)
			}
		}
		_, _ = g.ledger.AppendAudit(ctx, "global_kill_switch", actor, map[string]any{"errors": errs})
	}
	if len(errs) > 0 {
		return fmt.Errorf("kill-switch partial errors: %s", strings.Join(errs, "; "))
	}
	return nil
}

func (g *Gateway) PlatformOverview(ctx context.Context) PlatformSnapshot {
	if g.ledger != nil {
		_, _ = g.ledger.ExpireStaleIntents(ctx, g.now().Unix())
	}
	pol := DefaultRiskPolicy()
	if g.service != nil {
		pol = g.service.LoadPolicy(ctx)
	}
	safeMode, safeReason := g.haSafeModeStatus()

	g.mu.RLock()
	cs := g.closedStats
	g.mu.RUnlock()

	snap := PlatformSnapshot{
		HASafeMode:       safeMode,
		HASafeModeReason: safeReason,
		KillSwitchActive: pol.KillSwitchActive,
		DryRunOnly:       pol.DryRunOnly,
		MarketFreshness:  g.freshness.Snapshot(),
		Accounts:         []ledger.Account{},
		PendingIntents:   []ledger.OrderIntent{},
		RecentIntents:    []ledger.OrderIntent{},
		OpenPositions:    []PositionView{},
		ClosedTrades:     cs.ClosedTrades,
		WinTrades:        cs.WinTrades,
		LossTrades:       cs.LossTrades,
		RealizedPnL:      cs.RealizedPnL,
		WinRatePct:       cs.WinRatePct,
		BufferedSymbols:  g.bars.SymbolCount(),
		UpdatedAt:        g.now().Unix(),
	}
	if g.ledger != nil {
		if accs, err := g.ledger.ListAccounts(ctx); err == nil && accs != nil {
			snap.Accounts = accs
		}
		if pend, err := g.ledger.ListOrderIntents(ctx, "PENDING", 50); err == nil && pend != nil {
			snap.PendingIntents = pend
		}
		if recent, err := g.ledger.ListRecentNonPendingIntents(ctx, 20); err == nil && recent != nil {
			snap.RecentIntents = recent
		}
		if pos, err := g.ledger.ListPositions(ctx, ""); err == nil && pos != nil {
			views := make([]PositionView, 0, len(pos))
			for _, p := range pos {
				lastPx := p.AvgCost
				if g.bars != nil {
					if b, ok := g.bars.LatestBar(p.Symbol); ok && b.Close > 0 {
						lastPx = b.Close
					}
				}
				mv := lastPx * p.Qty
				uPnL := (lastPx - p.AvgCost) * p.Qty
				uPct := 0.0
				if p.AvgCost > 0 {
					uPct = (lastPx - p.AvgCost) / p.AvgCost * 100.0
				}
				views = append(views, PositionView{
					Position:         p,
					LastPrice:        lastPx,
					MarketValue:      math.Round(mv*100) / 100,
					UnrealizedPnL:    math.Round(uPnL*100) / 100,
					UnrealizedPnLPct: math.Round(uPct*100) / 100,
				})
			}
			snap.OpenPositions = views
		}
		if n, err := g.ledger.VerifyAuditChain(ctx); err == nil {
			snap.AuditEntries = n
			snap.AuditValid = true
		}
	}
	return snap
}

func randomIntentID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("INT-%d-%s", time.Now().Unix(), hex.EncodeToString(b[:]))
}
