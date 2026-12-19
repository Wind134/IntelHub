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
func (d *driftedBrokerAdapter) FetchOrderStatus(_ context.Context, brokerOrderID string) (OrderExecutionStatus, error) {
	return OrderExecutionStatus{BrokerOrderID: brokerOrderID, Status: "SUBMITTED"}, nil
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

type syncedBrokerAdapter struct {
	eq        float64
	pos       map[string]float64
	orders    map[string]OrderExecutionStatus
	nextOrdID string
}

func (s *syncedBrokerAdapter) Name() string { return "futu" }
func (s *syncedBrokerAdapter) LiveMode(_ context.Context) (bool, string, error) {
	return true, "SIMULATE", nil
}
func (s *syncedBrokerAdapter) SubmitLimitOrder(_ context.Context, intent ledger.OrderIntent) (string, error) {
	oid := s.nextOrdID
	if oid == "" {
		oid = "ORD-SYNC-1"
	}
	s.orders[oid] = OrderExecutionStatus{BrokerOrderID: oid, Status: "SUBMITTED", FilledQty: 0}
	return oid, nil
}
func (s *syncedBrokerAdapter) FetchOrderStatus(_ context.Context, brokerOrderID string) (OrderExecutionStatus, error) {
	st, ok := s.orders[brokerOrderID]
	if !ok {
		return OrderExecutionStatus{BrokerOrderID: brokerOrderID, Status: "SUBMITTED"}, nil
	}
	return st, nil
}
func (s *syncedBrokerAdapter) CancelAllOrders(_ context.Context) error { return nil }
func (s *syncedBrokerAdapter) FetchAccountState(_ context.Context) (float64, map[string]float64, error) {
	return s.eq, s.pos, nil
}

func TestReconcilerSyncsSubmittedExternalOrderWithoutFalseFreeze(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "rec_sync.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 18, 14, 35, 0, 0, time.UTC)
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	fg.SetClock(func() time.Time { return now })
	fg.RecordTick(market.MarketUS, "US:AAPL.US", now)

	gw := NewGateway(NewService(st, nil), led, fg, market.NewBarStore(100, cal), cal)
	gw.SetClock(func() time.Time { return now })
	ad := &syncedBrokerAdapter{
		eq:        10000.0,
		pos:       map[string]float64{},
		orders:    map[string]OrderExecutionStatus{},
		nextOrdID: "FUTU-ORD-100",
	}
	gw.RegisterAdapter("futu", ad)

	it, err := gw.ProposeIntent(ctx, ProposeRequest{
		IntentID:  "INT-EXT-1",
		AccountID: "futu_sim",
		Symbol:    "US:AAPL.US",
		Side:      "BUY",
		RefPrice:  100.0,
		StopLoss:  98.0,
	})
	if err != nil {
		t.Fatalf("ProposeIntent failed: %v", err)
	}
	submitted, err := gw.ApproveIntent(ctx, it.IntentID, 100.0, "tester")
	if err != nil || submitted.Status != "SUBMITTED" || submitted.BrokerOrderID != "FUTU-ORD-100" {
		t.Fatalf("expected SUBMITTED with FUTU-ORD-100, got status=%s oid=%s err=%v", submitted.Status, submitted.BrokerOrderID, err)
	}

	// Simulate async broker fill before 5-minute reconciliation runs.
	feeBase := 5.0
	ad.orders["FUTU-ORD-100"] = OrderExecutionStatus{
		BrokerOrderID: "FUTU-ORD-100",
		Status:        "FILLED",
		FilledQty:     it.Qty,
		AvgFillPrice:  100.0,
		Fee:           feeBase,
	}
	ad.pos = map[string]float64{"US:AAPL.US": it.Qty}
	ad.eq = 10000.0 - feeBase

	rec := NewReconciler(gw, 5*time.Minute, nil)
	results, err := rec.ReconcileOnce(ctx)
	if err != nil {
		t.Fatalf("ReconcileOnce failed: %v", err)
	}
	if len(results) != 1 || !results[0].Matched {
		t.Fatalf("expected matched reconcile after syncing fill, got %+v", results)
	}
	acc, _ := led.GetAccount(ctx, "futu_sim")
	if acc == nil || acc.ReconcileFrozen {
		t.Fatalf("expected futu_sim to remain unfrozen, got %+v", acc)
	}
	pos, _ := led.GetPosition(ctx, "futu_sim", "US:AAPL.US")
	if pos == nil || pos.Qty != it.Qty {
		t.Fatalf("expected synced position qty=%.4f, got %+v", it.Qty, pos)
	}
	after, _ := led.GetOrderIntent(ctx, it.IntentID)
	if after == nil || after.Status != "FILLED" || after.FilledQty != it.Qty {
		t.Fatalf("expected intent FILLED with filled_qty=%.4f, got %+v", it.Qty, after)
	}
}
