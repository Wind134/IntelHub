package quant

import (
	"context"
	"path/filepath"
	"testing"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

func TestMarketStrategyCatalogAndPersistence(t *testing.T) {
	cat := MarketStrategyCatalog()
	if len(cat) < 5 {
		t.Fatalf("expected >= 5 strategy templates, got %d", len(cat))
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "strat.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	_ = led.Migrate()

	gw := NewGateway(NewService(st, nil), led, market.NewFreshnessGuard(nil), market.NewBarStore(100, nil), nil)
	ctx := context.Background()

	// Incompatible strategy for CRYPTO must fail cleanly
	if _, err := gw.SetMarketStrategy(ctx, "CRYPTO", "CNFlowRotationTPlus1"); err == nil {
		t.Fatalf("expected incompatibility error assigning CN strategy to CRYPTO")
	}

	// Switch US strategy and verify persistence across reads
	updated, err := gw.SetMarketStrategy(ctx, "US", "AICatalystPullbackAlpha")
	if err != nil || updated.ActiveStrategyID != "AICatalystPullbackAlpha" {
		t.Fatalf("unexpected SetMarketStrategy result: %+v err=%v", updated, err)
	}
	states := gw.ListMarketStrategyStates(ctx, "US")
	if len(states) != 1 || states[0].ActiveStrategyID != "AICatalystPullbackAlpha" {
		t.Fatalf("expected persisted US strategy AICatalystPullbackAlpha, got %+v", states)
	}
}
