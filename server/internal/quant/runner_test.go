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

func TestStrategyRunnerGeneratesDeduplicatedBuyAndExitIntents(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "runner.db"))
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
	bars := market.NewBarStore(market.DefaultRingCapacity, cal)
	svc := NewService(st, nil)
	gw := NewGateway(svc, led, fg, bars, cal)
	gw.SetClock(func() time.Time { return now })

	// Feed a steady uptrend with volume expansion on the final 5m candle for CRYPTO:SOL/USDT
	base := now.Add(-1200 * time.Minute)
	for i := 0; i < 1200; i++ {
		px := 50.0 + float64(i)*0.03
		vol := 100.0
		if i >= 1190 {
			vol = 300.0
			px += 0.4
		}
		_ = bars.IngestBar(market.Bar{
			Symbol:      "CRYPTO:SOL/USDT",
			Timeframe:   "1m",
			CloseTimeMS: base.Add(time.Duration(i+1) * time.Minute).UnixMilli(),
			Open:        px - 0.1,
			High:        px + 0.15,
			Low:         px - 0.15,
			Close:       px,
			Volume:      vol,
		})
	}
	fg.RecordTick(market.MarketCrypto, "CRYPTO:SOL/USDT", now)

	var pushed []ledger.OrderIntent
	runner := NewStrategyRunner(gw, 60*time.Second, func(it ledger.OrderIntent) {
		pushed = append(pushed, it)
	})

	st1 := runner.ScanOnce(ctx)
	if st1.TotalScans != 1 || st1.ByMarket["CRYPTO"].SymbolsScanned < 1 {
		t.Fatalf("expected CRYPTO scanned in runner status, got %+v", st1)
	}
	if st1.ByMarket["CRYPTO"].HitsGenerated != 1 || len(pushed) != 1 {
		t.Fatalf("expected 1 generated BUY intent for CRYPTO:SOL/USDT, got hits=%d pushed=%d note=%s",
			st1.ByMarket["CRYPTO"].HitsGenerated, len(pushed), st1.ByMarket["CRYPTO"].LastNote)
	}

	// Second scan must deduplicate existing PENDING intent and not emit a duplicate.
	st2 := runner.ScanOnce(ctx)
	if st2.ByMarket["CRYPTO"].HitsGenerated != 0 || len(pushed) != 1 {
		t.Fatalf("expected deduped second scan (0 new hits), got hits=%d pushed=%d",
			st2.ByMarket["CRYPTO"].HitsGenerated, len(pushed))
	}

	// Reject pending BUY and simulate open position breached below stop loss -> exit SELL generated.
	_, _ = gw.RejectIntent(ctx, pushed[0].IntentID, "test", "tester")
	_ = led.UpsertPosition(ctx, ledger.Position{
		AccountID:    "okx_paper",
		Symbol:       "CRYPTO:SOL/USDT",
		Market:       market.MarketCrypto,
		Side:         "LONG",
		Qty:          10,
		AvgCost:      100,
		StopLoss:     95, // latestClose (~86.4) is well below 95 -> STOP_LOSS
		OpenedDayKey: "2026-12-17",
	})
	st3 := runner.ScanOnce(ctx)
	if st3.ByMarket["CRYPTO"].ExitsGenerated != 1 || len(pushed) != 2 || pushed[1].Side != "SELL" || !pushed[1].IsEmergencyExit {
		t.Fatalf("expected emergency exit SELL intent, got exits=%d pushed=%+v", st3.ByMarket["CRYPTO"].ExitsGenerated, pushed)
	}
}
