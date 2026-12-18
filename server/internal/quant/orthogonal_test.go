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

func TestOrthogonalRiskRegimeCrowdingExitsAndCooldown(t *testing.T) {
	// 1. EV Regime sizing caps
	bull := EvaluateMarketRegime(market.MarketUS, 30.0, 1.5)
	if bull.Regime != "BULL_TREND" || bull.MaxExposurePct != 1.0 {
		t.Fatalf("expected BULL_TREND 1.0, got %+v", bull)
	}
	chop := EvaluateMarketRegime(market.MarketCN, 12.0, 1.2)
	if chop.Regime != "WEAK_CHOP" || chop.MaxExposurePct != 0.30 {
		t.Fatalf("expected WEAK_CHOP 0.30, got %+v", chop)
	}
	stress := EvaluateMarketRegime(market.MarketCrypto, 35.0, 5.2)
	if stress.Regime != "STRESS_DEFENSIVE" || stress.MaxExposurePct != 0.0 {
		t.Fatalf("expected STRESS_DEFENSIVE 0.0, got %+v", stress)
	}

	// 2. Sector crowding gate
	d96 := EvaluateSectorCrowding("AI_CHIPS", 96.5)
	if !d96.BlockBuy || d96.ForceTrim || d96.Action != "STOP_BUY" {
		t.Fatalf("expected STOP_BUY at 96.5 pctile, got %+v", d96)
	}
	d99 := EvaluateSectorCrowding("AI_CHIPS", 99.2)
	if !d99.BlockBuy || !d99.ForceTrim || d99.Action != "FORCE_TRIM" {
		t.Fatalf("expected FORCE_TRIM at 99.2 pctile, got %+v", d99)
	}

	// 3. KHunter exits: elastic trailing stop & stale timeout
	cfg := DefaultExitConfig()
	now := time.Date(2026, 4, 20, 15, 0, 0, 0, time.UTC)
	pos := ledger.Position{
		Symbol:       "US:AAPL",
		Qty:          10,
		AvgCost:      100,
		StopLoss:     95,
		OpenedDayKey: "2026-04-18",
	}
	// Weak ADX uses tighter 1.8% trail: peak 110 -> stop 108.02 -> price 107.9 triggers exit
	decTrail := EvaluatePositionExit(pos, 107.9, 110.0, 16.0, now, cfg)
	if !decTrail.ShouldExit || decTrail.Reason != "ELASTIC_TRAILING_STOP" {
		t.Fatalf("expected ELASTIC_TRAILING_STOP on weak ADX pullback, got %+v", decTrail)
	}
	// Stale timeout after 12 days with +0.5% gain
	stalePos := ledger.Position{
		Symbol:       "HK:00700",
		Qty:          100,
		AvgCost:      400,
		StopLoss:     380,
		OpenedDayKey: "2026-04-05",
	}
	decStale := EvaluatePositionExit(stalePos, 402, 404, 20.0, now, cfg)
	if !decStale.ShouldExit || decStale.Reason != "STALE_TIMEOUT" {
		t.Fatalf("expected STALE_TIMEOUT after 15 calendar days at +0.5%%, got %+v", decStale)
	}

	// 4. Gateway integration: crowding + loss cooldown block BUY
	st, err := store.Open(filepath.Join(t.TempDir(), "ortho.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	_ = led.Migrate()
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	fg.SetClock(func() time.Time { return now })
	fg.RecordTick(market.MarketCrypto, "CRYPTO:SOLUSDT", now)
	gw := NewGateway(NewService(st, nil), led, fg, market.NewBarStore(100, cal), cal)
	gw.SetClock(func() time.Time { return now })
	gw.SetSectorCrowding("MEME", 97.5)

	_, err = gw.ProposeIntent(context.Background(), ProposeRequest{
		IntentID:  "CRD-1",
		AccountID: "okx_paper",
		Symbol:    "CRYPTO:SOLUSDT",
		Side:      "BUY",
		Sector:    "MEME",
		RefPrice:  100,
		StopLoss:  95,
	})
	if !errors.Is(err, ErrSectorCrowded) {
		t.Fatalf("expected ErrSectorCrowded, got %v", err)
	}

	gw.SetSectorCrowding("MEME", 40.0)
	gw.RecordLossCooldown("CRYPTO:SOLUSDT", 3*24*time.Hour)
	_, err = gw.ProposeIntent(context.Background(), ProposeRequest{
		IntentID:  "CLD-1",
		AccountID: "okx_paper",
		Symbol:    "CRYPTO:SOLUSDT",
		Side:      "BUY",
		Sector:    "MEME",
		RefPrice:  100,
		StopLoss:  95,
	})
	if !errors.Is(err, ErrLossCooldown) {
		t.Fatalf("expected ErrLossCooldown, got %v", err)
	}
}
