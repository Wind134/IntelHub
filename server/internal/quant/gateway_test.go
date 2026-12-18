package quant

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

type mockBrokerAdapter struct {
	name      string
	dryRun    bool
	trdEnv    string
	submitted []ledger.OrderIntent
	canceled  bool
}

func (m *mockBrokerAdapter) Name() string { return m.name }
func (m *mockBrokerAdapter) LiveMode(_ context.Context) (bool, string, error) {
	return m.dryRun, m.trdEnv, nil
}
func (m *mockBrokerAdapter) SubmitLimitOrder(_ context.Context, intent ledger.OrderIntent) (string, error) {
	m.submitted = append(m.submitted, intent)
	return "ORD-MOCK-1", nil
}
func (m *mockBrokerAdapter) CancelAllOrders(_ context.Context) error {
	m.canceled = true
	return nil
}
func (m *mockBrokerAdapter) FetchAccountState(_ context.Context) (float64, map[string]float64, error) {
	return 10000, map[string]float64{}, nil
}

func setupPhase0Gateway(t *testing.T, now time.Time) (*Gateway, *ledger.Repo, *market.FreshnessGuard, *Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "phase0.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate ledger: %v", err)
	}
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	fg.SetClock(func() time.Time { return now })
	bars := market.NewBarStore(200, cal)
	svc := NewService(st, nil)
	gw := NewGateway(svc, led, fg, bars, cal)
	gw.SetClock(func() time.Time { return now })
	return gw, led, fg, svc, st
}

func TestPhase0SafetyGatesAndHardThresholds(t *testing.T) {
	ctx := context.Background()
	// Friday 2026-12-18 14:35 UTC = 09:35 EST (US open) & CRYPTO 24/7
	now := time.Date(2026, 12, 18, 14, 35, 0, 0, time.UTC)
	gw, led, fg, _, _ := setupPhase0Gateway(t, now)

	// Record fresh US tick and stale CRYPTO tick (>30s)
	fg.RecordTick(market.MarketUS, "US:AAPL.US", now.Add(-10*time.Second))
	fg.RecordTick(market.MarketCrypto, "CRYPTO:BTC/USDT", now.Add(-50*time.Second))

	// 1. Stale market (CRYPTO) is blocked, while fresh market (US) succeeds independently.
	if _, err := gw.ProposeIntent(ctx, ProposeRequest{
		AccountID: "okx_paper",
		Symbol:    "CRYPTO:BTC/USDT",
		Side:      "BUY",
		RefPrice:  50000,
		StopLoss:  48000,
	}); !errors.Is(err, market.ErrMarketStale) {
		t.Fatalf("expected ErrMarketStale on CRYPTO, got %v", err)
	}

	// 2. HA-SafeMode blocks BUY (opening), allows SELL (emergency closing/stop-loss).
	gw.SetHASafeMode(true, "standby_active")
	if _, err := gw.ProposeIntent(ctx, ProposeRequest{
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  200,
		StopLoss:  195,
	}); !errors.Is(err, ErrHASafeModeActive) {
		t.Fatalf("expected ErrHASafeModeActive on BUY, got %v", err)
	}
	_ = led.UpsertPosition(ctx, ledger.Position{
		AccountID:    "futu_sim",
		Symbol:       "US:AAPL.US",
		Market:       market.MarketUS,
		Side:         "LONG",
		Qty:          10,
		AvgCost:      200,
		OpenedDayKey: "2026-12-17",
	})
	if _, err := gw.ProposeIntent(ctx, ProposeRequest{
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "SELL",
		Qty:       10,
		RefPrice:  195,
	}); err != nil {
		t.Fatalf("expected SELL allowed under HA-SafeMode, got %v", err)
	}
	gw.SetHASafeMode(false, "")
	_ = led.UpsertPosition(ctx, ledger.Position{AccountID: "futu_sim", Symbol: "US:AAPL.US", Qty: 0})

	// 3. TrdEnv="REAL" mismatches DryRunOnly=true -> hard block.
	realAdapter := &mockBrokerAdapter{name: "futu", dryRun: false, trdEnv: "REAL"}
	gw.RegisterAdapter("futu", realAdapter)
	if _, err := gw.ProposeIntent(ctx, ProposeRequest{
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  200,
		StopLoss:  195,
	}); !errors.Is(err, ErrTrdEnvMismatch) {
		t.Fatalf("expected ErrTrdEnvMismatch when adapter is REAL, got %v", err)
	}
	gw.RegisterAdapter("futu", &mockBrokerAdapter{name: "futu", dryRun: true, trdEnv: "SIMULATE"})

	// 4. HK single-lot exceeding 1% risk budget -> ErrLotRiskExceeded.
	hkTime := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC) // 10:00 HKT
	gwHK, ledHK, fgHK, _, _ := setupPhase0Gateway(t, hkTime)
	fgHK.RecordTick(market.MarketHK, "HK:00700.HK", hkTime.Add(-5*time.Second))
	_ = ledHK.UpsertInstrument(ctx, market.Instrument{
		Symbol:   "HK:00700.HK",
		LotSize:  100,
		Currency: "HKD",
	})
	// Account futu_sim equity = 10,000 HKD -> 1% max risk = 100 HKD.
	// 100 shares * (400 - 380 = 20 HKD stop) = 2,000 HKD risk >> 100 HKD -> must refuse!
	if _, err := gwHK.ProposeIntent(ctx, ProposeRequest{
		AccountID: "futu_sim",
		Symbol:    "HK:00700.HK",
		Side:      "BUY",
		RefPrice:  400,
		StopLoss:  380,
	}); !errors.Is(err, ErrLotRiskExceeded) {
		t.Fatalf("expected ErrLotRiskExceeded when 1 lot exceeds 1%% account equity, got %v", err)
	}

	// 5. US PDT limit (equity < $25k with 3 day-trades used -> block 4th)
	_ = led.RecordPDTEvent(ctx, "futu_sim", "US:NVDA.US", "2026-12-16")
	_ = led.RecordPDTEvent(ctx, "futu_sim", "US:TSLA.US", "2026-12-17")
	_ = led.RecordPDTEvent(ctx, "futu_sim", "US:MSFT.US", "2026-12-18")
	if _, err := gw.ProposeIntent(ctx, ProposeRequest{
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  200,
		StopLoss:  195,
	}); !errors.Is(err, ErrPDTLimitReached) {
		t.Fatalf("expected ErrPDTLimitReached after 3 day-trades under $25k, got %v", err)
	}

	// 6. A-share T+1 rule check
	if err := CheckCNTradingRules("SELL", "2026-12-18", "2026-12-18", 10.0, 10.1); !errors.Is(err, ErrAShareTPlusOne) {
		t.Fatalf("expected ErrAShareTPlusOne, got %v", err)
	}
}

func TestPhase0ApprovalTTLExpirationSlippageAndAuditChain(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 14, 35, 0, 0, time.UTC)
	gw, led, fg, _, _ := setupPhase0Gateway(t, now)
	fg.RecordTick(market.MarketUS, "US:AAPL.US", now.Add(-5*time.Second))

	// Valid US intent (10,000 HKD ~= $1,282 USD -> 1% risk = 100 HKD ~= $12.82 USD; stop $2 -> ~6 shares)
	it1, err := gw.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "intent-ttl-test",
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  100,
		StopLoss:  98,
	})
	if err != nil || it1.Qty <= 0 {
		t.Fatalf("ProposeIntent failed: %v qty=%.4f", err, it1.Qty)
	}

	// Advance clock past 5-minute TTL -> ApproveIntent must expire it
	gw.SetClock(func() time.Time { return now.Add(6 * time.Minute) })
	if _, err := gw.ApproveIntent(ctx, it1.IntentID, 100.1, "tester"); !errors.Is(err, ErrIntentExpired) {
		t.Fatalf("expected ErrIntentExpired past 5m TTL, got %v", err)
	}

	// Slippage drift > 1.0% -> ApproveIntent must reject it
	gw.SetClock(func() time.Time { return now })
	it2, err := gw.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "intent-slip-test",
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  100,
		StopLoss:  98,
	})
	if err != nil {
		t.Fatalf("ProposeIntent 2 failed: %v", err)
	}
	if _, err := gw.ApproveIntent(ctx, it2.IntentID, 101.8, "tester"); !errors.Is(err, ErrSlippageExceeded) {
		t.Fatalf("expected ErrSlippageExceeded at +1.8%% drift, got %v", err)
	}

	// Normal approval within TTL & slippage -> shadow fill + valid audit chain
	it3, err := gw.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "intent-ok-test",
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  100,
		StopLoss:  98,
	})
	if err != nil {
		t.Fatalf("ProposeIntent 3 failed: %v", err)
	}
	filled, err := gw.ApproveIntent(ctx, it3.IntentID, 100.2, "tester")
	if err != nil || filled.Status != "FILLED" {
		t.Fatalf("expected FILLED, got status=%s err=%v", filled.Status, err)
	}
	snap := gw.PlatformOverview(ctx)
	if !snap.AuditValid || snap.AuditEntries < 5 {
		t.Fatalf("expected valid audit chain (>=5 entries), got valid=%v count=%d", snap.AuditValid, snap.AuditEntries)
	}
	if _, err := led.VerifyAuditChain(ctx); err != nil {
		t.Fatalf("VerifyAuditChain failed: %v", err)
	}
}

func TestApproveIntentUsesLatestBarSlippageAndLotSafety(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 14, 35, 0, 0, time.UTC)
	gw, led, fg, svc, _ := setupPhase0Gateway(t, now)
	fg.RecordTick(market.MarketUS, "US:AAPL.US", now.Add(-5*time.Second))

	// 1. When currentPrice=0, ApproveIntent reads latest RAM bar and rejects slippage drift > 1%.
	itSlip, err := gw.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "intent-ram-slip",
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  100.0,
		StopLoss:  98.0,
	})
	if err != nil {
		t.Fatalf("ProposeIntent slippage test: %v", err)
	}
	_ = gw.bars.IngestBar(market.Bar{
		Symbol:      "US:AAPL.US",
		Timeframe:   "1m",
		CloseTimeMS: now.Add(-10 * time.Second).UnixMilli(),
		Open:        102.0,
		High:        102.5,
		Low:         101.8,
		Close:       102.2,
		Volume:      1000,
	})
	if _, err := gw.ApproveIntent(ctx, itSlip.IntentID, 0, "tester"); !errors.Is(err, ErrSlippageExceeded) {
		t.Fatalf("expected ErrSlippageExceeded from latest RAM bar when currentPrice=0, got %v", err)
	}

	// 2. When live bar is within 1%, ApproveIntent fills at live bar close when currentPrice=0.
	itOk, err := gw.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "intent-ram-ok",
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  102.0,
		StopLoss:  100.0,
	})
	if err != nil {
		t.Fatalf("ProposeIntent ok test: %v", err)
	}
	filled, err := gw.ApproveIntent(ctx, itOk.IntentID, 0, "tester")
	if err != nil || filled.Status != "FILLED" {
		t.Fatalf("expected FILLED using fresh RAM bar, got status=%s err=%v", filled.Status, err)
	}

	// 2b. SIMULATE account falls back to intent.RefPrice when cached RAM bar is stale (>TTL).
	gwStaleSim, _, fgStaleSim, _, _ := setupPhase0Gateway(t, now)
	fgStaleSim.RecordTick(market.MarketUS, "US:AAPL.US", now.Add(-5*time.Second))
	_ = gwStaleSim.bars.IngestBar(market.Bar{
		Symbol:      "US:AAPL.US",
		Timeframe:   "1m",
		CloseTimeMS: now.Add(-2 * time.Hour).UnixMilli(),
		Open:        140.0,
		High:        141.0,
		Low:         139.0,
		Close:       140.0,
		Volume:      500,
	})
	itStaleSim, err := gwStaleSim.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "intent-stale-sim-fallback",
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  102.0,
		StopLoss:  100.0,
	})
	if err != nil {
		t.Fatalf("ProposeIntent stale sim fallback: %v", err)
	}
	filledStaleSim, err := gwStaleSim.ApproveIntent(ctx, itStaleSim.IntentID, 0, "tester")
	if err != nil || filledStaleSim.Status != "FILLED" {
		t.Fatalf("expected SIMULATE stale bar fallback to fill, got status=%s err=%v", filledStaleSim.Status, err)
	}

	// 3. REAL account requires non-stale bar when currentPrice=0 (both missing and expired bars rejected).
	_ = led.UpsertAccount(ctx, ledger.Account{
		AccountID:    "futu_real",
		Broker:       "futu",
		TrdEnv:       "REAL",
		BaseCurrency: "USD",
		Equity:       50000,
		Cash:         50000,
	})
	_, _ = svc.SavePolicy(ctx, RiskPolicy{DryRunOnly: false})
	gw.RegisterAdapter("futu", &mockBrokerAdapter{name: "futu", dryRun: false, trdEnv: "REAL"})
	fg.RecordTick(market.MarketUS, "US:NVDA.US", now.Add(-5*time.Second))
	itReal, err := gw.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "intent-real-stale",
		AccountID: "futu_real",
		Symbol:    "US:NVDA.US",
		Side:      "BUY",
		RefPrice:  130.0,
		StopLoss:  125.0,
	})
	if err != nil {
		t.Fatalf("ProposeIntent REAL test: %v", err)
	}
	if _, err := gw.ApproveIntent(ctx, itReal.IntentID, 0, "tester"); !errors.Is(err, ErrMarketPriceStale) {
		t.Fatalf("expected ErrMarketPriceStale for REAL account without RAM bar, got %v", err)
	}

	fg.RecordTick(market.MarketUS, "US:SPY.US", now.Add(-5*time.Second))
	_ = gw.bars.IngestBar(market.Bar{
		Symbol:      "US:SPY.US",
		Timeframe:   "1m",
		CloseTimeMS: now.Add(-5 * time.Minute).UnixMilli(),
		Open:        500.0,
		High:        501.0,
		Low:         499.0,
		Close:       500.0,
		Volume:      500,
	})
	itSpyExpired, err := gw.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "intent-real-spy-expired",
		AccountID: "futu_real",
		Symbol:    "US:SPY.US",
		Side:      "BUY",
		RefPrice:  500.0,
		StopLoss:  490.0,
	})
	if err != nil {
		t.Fatalf("ProposeIntent SPY REAL expired test: %v", err)
	}
	if _, err := gw.ApproveIntent(ctx, itSpyExpired.IntentID, 0, "tester"); !errors.Is(err, ErrMarketPriceStale) {
		t.Fatalf("expected ErrMarketPriceStale for REAL account with -5m expired bar, got %v", err)
	}

	// 4. Unregistered HK BUY requires explicit instrument lot_size; unregistered CN BUY defaults to 100.
	hkTime := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC) // 10:00 HKT / CST
	gwAsia, _, fgAsia, _, _ := setupPhase0Gateway(t, hkTime)
	fgAsia.RecordTick(market.MarketHK, "HK:00005.HK", hkTime.Add(-5*time.Second))
	fgAsia.RecordTick(market.MarketCN, "CN:000001.SZ", hkTime.Add(-5*time.Second))

	if _, err := gwAsia.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "hk-no-meta",
		AccountID: "futu_sim",
		Symbol:    "HK:00005.HK",
		Side:      "BUY",
		RefPrice:  70.0,
		StopLoss:  68.0,
	}); !errors.Is(err, ErrInstrumentMetadataRequired) {
		t.Fatalf("expected ErrInstrumentMetadataRequired for unregistered HK symbol, got %v", err)
	}

	cnIt, err := gwAsia.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "cn-default-lot",
		AccountID: "cn_shadow",
		Symbol:    "CN:000001.SZ",
		Side:      "BUY",
		RefPrice:  10.0,
		StopLoss:  9.5,
	})
	if err != nil {
		t.Fatalf("ProposeIntent CN unregistered failed: %v", err)
	}
	if int(cnIt.Qty)%100 != 0 || cnIt.Qty < 100 {
		t.Fatalf("expected CN qty multiple of 100 board lot, got %.2f", cnIt.Qty)
	}
}
