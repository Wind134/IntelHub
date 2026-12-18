package quant

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

type driftedBrokerAdapter struct {
	eq  float64
	pos map[string]float64
}

func (d *driftedBrokerAdapter) Name() string { return "futu" }
func (d *driftedBrokerAdapter) LiveMode(_ context.Context) (bool, string, error) {
	return true, "SIMULATE", nil
}
func (d *driftedBrokerAdapter) SubmitLimitOrder(_ context.Context, _ ledger.OrderIntent) (string, error) {
	return "", nil
}
func (d *driftedBrokerAdapter) CancelAllOrders(_ context.Context) error { return nil }
func (d *driftedBrokerAdapter) FetchAccountState(_ context.Context) (float64, map[string]float64, error) {
	return d.eq, d.pos, nil
}

func TestReconcilerFreezesDriftedAccountAndFiresAlert(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "rec.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	gw := NewGateway(NewService(st, nil), led, market.NewFreshnessGuard(nil), market.NewBarStore(100, nil), nil)
	gw.RegisterAdapter("futu", &driftedBrokerAdapter{
		eq:  8500.0, // Local futu_sim seeded at 10000 HKD -> clear drift!
		pos: map[string]float64{"HK:00700.HK": 100},
	})

	var alerts []ledger.ReconcileResult
	rec := NewReconciler(gw, 5*time.Minute, func(ctx context.Context, res ledger.ReconcileResult) {
		alerts = append(alerts, res)
	})
	results, err := rec.ReconcileOnce(context.Background())
	if err != nil {
		t.Fatalf("ReconcileOnce failed: %v", err)
	}
	if len(results) != 1 || results[0].Matched {
		t.Fatalf("expected drifted reconcile result, got %+v", results)
	}
	if len(alerts) != 1 {
		t.Fatalf("expected 1 drift alert callback, got %d", len(alerts))
	}
	acc, _ := led.GetAccount(context.Background(), "futu_sim")
	if acc == nil || !acc.ReconcileFrozen {
		t.Fatalf("expected futu_sim frozen after drift, got %+v", acc)
	}
}
