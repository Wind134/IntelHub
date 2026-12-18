package ledger

import (
	"context"
	"path/filepath"
	"testing"

	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

func TestFrozenSignalsAndSourceLeaderboard(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "forward.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	r := NewRepo(st)
	if err := r.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ctx := context.Background()
	_, created, err := r.SaveFrozenSignal(ctx, FrozenSignal{
		SignalID:         "SIG-1",
		EventCode:        "EVT-1",
		Symbol:           "US:AAPL",
		Market:           market.MarketUS,
		SourceName:       "sec-edgar",
		BullCase:         "Buyback + services margin expansion",
		InvalidationRule: "Close below 180",
		Confidence:       82,
		RefPrice:         190,
	})
	if err != nil || !created {
		t.Fatalf("SaveFrozenSignal 1 failed: created=%v err=%v", created, err)
	}
	// Duplicate SignalID must remain immutable
	_, createdDup, _ := r.SaveFrozenSignal(ctx, FrozenSignal{
		SignalID:   "SIG-1",
		Symbol:     "US:AAPL",
		BullCase:   "Tampered",
		Confidence: 99,
	})
	if createdDup {
		t.Fatalf("expected immutable ignore on duplicate signal_id")
	}

	_, _, err = r.SaveFrozenSignal(ctx, FrozenSignal{
		SignalID:   "SIG-2",
		Symbol:     "HK:00700",
		SourceName: "twitter-rumor",
		BullCase:   "Unverified chatter",
		Confidence: 55,
		RefPrice:   400,
	})
	if err != nil {
		t.Fatalf("SaveFrozenSignal 2 failed: %v", err)
	}

	if _, err := r.RecordForwardOutcome(ctx, "SIG-1", 5, 4.5, 1.2); err != nil {
		t.Fatalf("RecordForwardOutcome 1 failed: %v", err)
	}
	if _, err := r.RecordForwardOutcome(ctx, "SIG-2", 5, -1.5, 1.0); err != nil {
		t.Fatalf("RecordForwardOutcome 2 failed: %v", err)
	}

	board, err := r.ListSourceLeaderboard(ctx, 5)
	if err != nil || len(board) != 2 {
		t.Fatalf("expected 2 sources on leaderboard, got %+v err=%v", board, err)
	}
	if board[0].SourceName != "sec-edgar" || board[0].WinRatePct != 100.0 {
		t.Fatalf("expected sec-edgar top at 100%% win rate, got %+v", board[0])
	}
	if board[1].SourceName != "twitter-rumor" || board[1].WinRatePct != 0.0 {
		t.Fatalf("expected twitter-rumor at 0%% win rate, got %+v", board[1])
	}
}
