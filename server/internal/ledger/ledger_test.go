package ledger

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

func TestLedgerMigrateAuditChainAndReconciliation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	repo := NewRepo(st)
	if err := repo.Migrate(); err != nil {
		t.Fatalf("migrate ledger: %v", err)
	}

	ctx := context.Background()
	accs, err := repo.ListAccounts(ctx)
	if err != nil || len(accs) < 3 {
		t.Fatalf("expected seeded accounts (>=3), got %d err=%v", len(accs), err)
	}

	// Idempotent OrderIntent creation
	it := OrderIntent{
		IntentID:       "intent-001",
		AccountID:      "futu_sim",
		Symbol:         "HK:00700.HK",
		Market:         market.MarketHK,
		Side:           "BUY",
		Qty:            100,
		RefPrice:       380,
		LimitPrice:     381.9,
		StopLoss:       365,
		MaxSlippagePct: 1.0,
		ExpectedTrdEnv: "SIMULATE",
		Status:         "PENDING",
		ExpiresAt:      9999999999,
	}
	got1, created1, err := repo.CreateOrderIntent(ctx, it)
	if err != nil || !created1 || got1.IntentID != "intent-001" {
		t.Fatalf("first intent insert failed: created=%v err=%v", created1, err)
	}
	got2, created2, err := repo.CreateOrderIntent(ctx, OrderIntent{IntentID: "intent-001", AccountID: "futu_sim", Symbol: "HK:00700.HK", Market: market.MarketHK, Side: "BUY", Qty: 999, RefPrice: 1, LimitPrice: 1, ExpectedTrdEnv: "SIMULATE", Status: "PENDING", ExpiresAt: 1})
	if err != nil || created2 || got2.Qty != 100 {
		t.Fatalf("expected idempotent duplicate to preserve original qty=100, created=%v got=%+v err=%v", created2, got2, err)
	}

	// Audit hash chain + tamper detection
	if _, err := repo.AppendAudit(ctx, "intent_created", "quant", map[string]any{"id": "intent-001"}); err != nil {
		t.Fatalf("append audit 1: %v", err)
	}
	if _, err := repo.AppendAudit(ctx, "intent_approved", "user", map[string]any{"id": "intent-001"}); err != nil {
		t.Fatalf("append audit 2: %v", err)
	}
	n, err := repo.VerifyAuditChain(ctx)
	if err != nil || n != 2 {
		t.Fatalf("expected valid audit chain len=2, got n=%d err=%v", n, err)
	}

	// PDT rolling counter
	_ = repo.RecordPDTEvent(ctx, "futu_sim", "US:AAPL.US", "2026-12-14")
	_ = repo.RecordPDTEvent(ctx, "futu_sim", "US:NVDA.US", "2026-12-18")
	cnt, err := repo.CountPDTWindow(ctx, "futu_sim", "2026-12-14")
	if err != nil || cnt != 2 {
		t.Fatalf("expected 2 PDT events, got %d err=%v", cnt, err)
	}

	// Reconciliation accepts Futu-native broker symbol format (HK.00700) for HK:00700.HK without false freeze.
	_ = repo.UpsertPosition(ctx, Position{
		AccountID: "futu_sim",
		Symbol:    "HK:00700.HK",
		Market:    market.MarketHK,
		Side:      "LONG",
		Qty:       100,
		AvgCost:   380,
	})
	recMatch, err := repo.ReconcileAccount(ctx, "futu_sim", 10000, map[string]float64{"HK.00700": 100}, 1.0)
	if err != nil || !recMatch.Matched {
		t.Fatalf("expected normalized HK.00700 == HK:00700.HK match, got %+v err=%v", recMatch, err)
	}
	accBeforeDrift, _ := repo.GetAccount(ctx, "futu_sim")
	if accBeforeDrift == nil || accBeforeDrift.ReconcileFrozen {
		t.Fatalf("expected futu_sim to remain unfrozen when broker reports HK.00700 matching local HK:00700.HK")
	}

	// Reconciliation drift automatically freezes account and appends audit record
	rec, err := repo.ReconcileAccount(ctx, "futu_sim", 10000, map[string]float64{"HK:00700.HK": 200}, 1.0)
	if err != nil || rec.Matched || !strings.Contains(rec.DriftSummary, "qty") {
		t.Fatalf("expected position drift detection, got %+v err=%v", rec, err)
	}
	accAfter, _ := repo.GetAccount(ctx, "futu_sim")
	if accAfter == nil || !accAfter.ReconcileFrozen {
		t.Fatalf("expected futu_sim frozen on drift, got %+v", accAfter)
	}

	// Verify tamper detection works when payload is modified behind the scenes
	st.LockWrite()
	_, _ = st.WriteDB().Exec(`UPDATE q_audit_chain SET payload_json = '{"tampered":true}' WHERE id = 1`)
	st.UnlockWrite()
	if _, err := repo.VerifyAuditChain(ctx); err == nil {
		t.Fatalf("expected VerifyAuditChain to catch tampering")
	}
}
