package quant

import (
	"context"
	"path/filepath"
	"testing"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

func TestMarketStrategyCatalogAndConcurrentActivation(t *testing.T) {
	cat := MarketStrategyCatalog()
	if len(cat) != 14 {
		t.Fatalf("expected 14 curated strategy templates, got %d", len(cat))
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
	if _, err := gw.ToggleMarketStrategy(ctx, "CRYPTO", "CNFlowRotationTPlus1", true); err == nil {
		t.Fatalf("expected incompatibility error assigning CN strategy to CRYPTO")
	}

	// Enable multiple strategies concurrently on US market
	if _, err := gw.ToggleMarketStrategy(ctx, "US", "USVolSqueezeBreakout", true); err != nil {
		t.Fatalf("toggle enable USVolSqueezeBreakout failed: %v", err)
	}
	if _, err := gw.ToggleMarketStrategy(ctx, "US", "AICatalystPullbackAlpha", true); err != nil {
		t.Fatalf("toggle enable AICatalystPullbackAlpha failed: %v", err)
	}
	// Disable one of the defaults and verify remaining concurrent IDs
	updated, err := gw.ToggleMarketStrategy(ctx, "US", "HKUSAdxMomentumSwing", false)
	if err != nil {
		t.Fatalf("toggle disable HKUSAdxMomentumSwing failed: %v", err)
	}
	if len(updated.ActiveStrategyIDs) != 3 {
		t.Fatalf("expected 3 concurrent US strategies active, got %+v", updated.ActiveStrategyIDs)
	}
}
