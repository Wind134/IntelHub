package market

import (
	"testing"
	"time"
)

func TestAnalyzeResonanceMultiTimeframe(t *testing.T) {
	cal := NewCalendar()
	store := NewBarStore(DefaultRingCapacity, cal)
	base := time.Date(2026, 4, 20, 13, 30, 0, 0, time.UTC)

	// Feed 180 ascending 1m bars (3 hours -> 36x 5m, 6x 30m) with rising volume at the end
	px := 100.0
	for i := 0; i < 180; i++ {
		ts := base.Add(time.Duration(i+1) * time.Minute)
		vol := 1000.0
		if i >= 175 {
			vol = 2200.0
		}
		err := store.IngestBar(Bar{
			Symbol:      "US:AAPL",
			Timeframe:   "1m",
			CloseTimeMS: ts.UnixMilli(),
			Open:        px,
			High:        px + 0.35,
			Low:         px - 0.15,
			Close:       px + 0.25,
			Volume:      vol,
		})
		if err != nil {
			t.Fatalf("ingest bar %d: %v", i, err)
		}
		px += 0.20
	}

	rep, err := AnalyzeResonance(store, "US:AAPL")
	if err != nil {
		t.Fatalf("AnalyzeResonance failed: %v", err)
	}
	if !rep.Aligned || !rep.MacroTrendUp || !rep.MicroSetupReady || rep.Score < 70 {
		t.Fatalf("expected strong aligned resonance on rising bars, got %+v", rep)
	}
	if rep.SuggestedStopLoss <= 0 || rep.SuggestedStopLoss >= rep.LatestClose {
		t.Fatalf("expected valid protective stop below latest close, got stop=%.2f close=%.2f", rep.SuggestedStopLoss, rep.LatestClose)
	}
	if rep.BarsCount5m < 30 || rep.BarsCount30m < 5 || rep.BarsCount1d != 1 {
		t.Fatalf("unexpected bar synthesis counts: 5m=%d 30m=%d 1d=%d", rep.BarsCount5m, rep.BarsCount30m, rep.BarsCount1d)
	}
}
