package market

import (
	"testing"
	"time"
)

func TestAnalyzeResonanceMultiTimeframe(t *testing.T) {
	cal := NewCalendar()
	store := NewBarStore(DefaultRingCapacity, cal)
	base := time.Date(2026, 4, 20, 0, 0, 0, 0, time.UTC)

	// Feed 720 ascending 1m bars (12 hours -> 144x 5m, 24x 30m) with rising volume at the end
	px := 100.0
	for i := 0; i < 720; i++ {
		ts := base.Add(time.Duration(i+1) * time.Minute)
		vol := 1000.0
		if i >= 715 {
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
		px += 0.10
	}
	ext1d := []Bar{
		{Symbol: "US:AAPL.US", Timeframe: "1d", CloseTimeMS: base.Add(-24 * time.Hour).UnixMilli(), Open: 92, High: 96, Low: 91, Close: 95, Volume: 10000},
		{Symbol: "US:AAPL.US", Timeframe: "1d", CloseTimeMS: base.UnixMilli(), Open: 95, High: 101, Low: 94, Close: 100, Volume: 12000},
		{Symbol: "US:AAPL.US", Timeframe: "1d", CloseTimeMS: base.Add(12 * time.Hour).UnixMilli(), Open: 100, High: 173, Low: 99, Close: 172, Volume: 15000},
	}

	rep, err := AnalyzeResonanceWithDaily(store, "US:AAPL", ext1d)
	if err != nil {
		t.Fatalf("AnalyzeResonanceWithDaily failed: %v", err)
	}
	if !rep.SampleSufficient || !rep.Aligned || !rep.MacroTrendUp || !rep.MicroSetupReady || rep.Score < 70 {
		t.Fatalf("expected strong aligned resonance on rising bars, got %+v", rep)
	}
	if rep.SuggestedStopLoss <= 0 || rep.SuggestedStopLoss >= rep.LatestClose {
		t.Fatalf("expected valid protective stop below latest close, got stop=%.2f close=%.2f", rep.SuggestedStopLoss, rep.LatestClose)
	}
	if rep.BarsCount5m < 30 || rep.BarsCount30m < 21 || rep.BarsCount1d < 2 {
		t.Fatalf("unexpected bar synthesis counts: 5m=%d 30m=%d 1d=%d", rep.BarsCount5m, rep.BarsCount30m, rep.BarsCount1d)
	}
}

func TestAnalyzeResonanceInsufficientSamplesGated(t *testing.T) {
	cal := NewCalendar()
	store := NewBarStore(DefaultRingCapacity, cal)
	base := time.Date(2026, 4, 20, 13, 30, 0, 0, time.UTC)

	px := 100.0
	for i := 0; i < 180; i++ {
		ts := base.Add(time.Duration(i+1) * time.Minute)
		_ = store.IngestBar(Bar{
			Symbol:      "CRYPTO:SOL/USDT",
			Timeframe:   "1m",
			CloseTimeMS: ts.UnixMilli(),
			Open:        px,
			High:        px + 0.35,
			Low:         px - 0.15,
			Close:       px + 0.25,
			Volume:      2000,
		})
		px += 0.20
	}

	rep, err := AnalyzeResonance(store, "CRYPTO:SOL/USDT")
	if err != nil {
		t.Fatalf("AnalyzeResonance failed: %v", err)
	}
	if rep.SampleSufficient {
		t.Fatalf("expected SampleSufficient=false for 6x30m / 1x1d, got %+v", rep)
	}
	if rep.SampleWarning == "" {
		t.Fatalf("expected non-empty SampleWarning, got %+v", rep)
	}
	if rep.MacroTrendUp || rep.Aligned || rep.Score >= 70 {
		t.Fatalf("expected gated score/aligned on insufficient sample, got %+v", rep)
	}
}

func TestComputeADXShortSampleBounded(t *testing.T) {
	// 6 bars (>=4, <period+1) actually exercises the short-sample path-ratio fallback.
	bars := []Bar{
		{Open: 100, High: 112, Low: 100, Close: 112},
		{Open: 112, High: 113, Low: 112, Close: 113},
		{Open: 113, High: 114, Low: 113, Close: 114},
		{Open: 114, High: 115, Low: 114, Close: 115},
		{Open: 115, High: 116, Low: 115, Close: 116},
		{Open: 116, High: 117, Low: 116, Close: 117},
	}
	adx := ComputeADX(bars, 14)
	if adx <= 0 || adx > 60.0 {
		t.Fatalf("expected short-sample ADX in (0, 60], got %.2f", adx)
	}
}
