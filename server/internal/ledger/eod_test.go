package ledger

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

func TestZeroTokenEODSettlementAndFees(t *testing.T) {
	hkFee := EstimateTradeFee(market.MarketHK, "BUY", 100000)
	if math.Abs(hkFee-130.0) > 1e-6 {
		t.Fatalf("expected HK 0.13%% (incl 0.1%% stamp duty) = 130, got %.4f", hkFee)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "eod.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	r := NewRepo(st)
	if err := r.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ctx := context.Background()
	repNormal, err := r.ComputeEODSettlement(ctx, EODInput{
		ReportDate: "2026-04-20",
		AccountID:  "futu_sim",
		PrevEquity: 9900,
		PeakEquity: 10050,
		Wins:       2,
		Losses:     1,
		TotalFees:  18.5,
	})
	if err != nil {
		t.Fatalf("ComputeEODSettlement normal failed: %v", err)
	}
	if repNormal.NeedsLLMPostmortem || repNormal.DailyPnL != 100 {
		t.Fatalf("unexpected normal EOD report: %+v", repNormal)
	}

	repAnomaly, err := r.ComputeEODSettlement(ctx, EODInput{
		ReportDate:            "2026-04-21",
		AccountID:             "futu_sim",
		PrevEquity:            10400, // 10000 vs 10400 = -3.85%
		PeakEquity:            10500,
		ConsecutiveStopLosses: 3,
	})
	if err != nil {
		t.Fatalf("ComputeEODSettlement anomaly failed: %v", err)
	}
	if !repAnomaly.NeedsLLMPostmortem {
		t.Fatalf("expected NeedsLLMPostmortem=true on 3 consecutive losses & -3.85%% draw")
	}

	list, err := r.ListEODReports(ctx, "futu_sim", 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 persisted EOD reports, got %+v err=%v", list, err)
	}
}
