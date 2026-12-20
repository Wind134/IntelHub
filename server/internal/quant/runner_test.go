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
	pol := svc.LoadPolicy(ctx)
	pol.PaperAutoExecute = false
	pol.AutoExecuteEmergencyStop = false
	_, _ = svc.SavePolicy(ctx, pol)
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

func TestStrategyRunnerSkipsClosedMarketAndDedupsSameBarAfterRejection(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "runner_dedup.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Saturday 2026-12-19 14:00 UTC -> CN/HK/US closed, CRYPTO open.
	now := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	fg.SetClock(func() time.Time { return now })
	bars := market.NewBarStore(market.DefaultRingCapacity, cal)
	svc := NewService(st, nil)
	pol := svc.LoadPolicy(ctx)
	pol.PaperAutoExecute = false
	pol.AutoExecuteEmergencyStop = false
	_, _ = svc.SavePolicy(ctx, pol)
	gw := NewGateway(svc, led, fg, bars, cal)
	gw.SetClock(func() time.Time { return now })

	base := now.Add(-1200 * time.Minute)
	for i := 0; i < 1200; i++ {
		px := 50.0 + float64(i)*0.03
		vol := 100.0
		if i >= 1190 {
			vol = 300.0
			px += 0.4
		}
		for _, sym := range []string{"CN:600519.SH", "CRYPTO:SOL/USDT"} {
			_ = bars.IngestBar(market.Bar{
				Symbol:      sym,
				Timeframe:   "1m",
				CloseTimeMS: base.Add(time.Duration(i+1) * time.Minute).UnixMilli(),
				Open:        px - 0.1,
				High:        px + 0.15,
				Low:         px - 0.15,
				Close:       px,
				Volume:      vol,
			})
		}
	}
	fg.RecordTick(market.MarketCN, "CN:600519.SH", now)
	fg.RecordTick(market.MarketCrypto, "CRYPTO:SOL/USDT", now)

	var pushed []ledger.OrderIntent
	runner := NewStrategyRunner(gw, 60*time.Second, func(it ledger.OrderIntent) {
		pushed = append(pushed, it)
	})

	// Pass 1: CN must skip closed market with clear note; CRYPTO generates 1 BUY intent.
	st1 := runner.ScanOnce(ctx)
	if st1.ByMarket["CN"].HitsGenerated != 0 || st1.ByMarket["CN"].LastNote != "休市中，暂停自动开仓扫描" {
		t.Fatalf("expected CN closed-market skip, got %+v", st1.ByMarket["CN"])
	}
	if st1.ByMarket["CRYPTO"].HitsGenerated != 1 || len(pushed) != 1 {
		t.Fatalf("expected 1 CRYPTO BUY intent, got hits=%d pushed=%d", st1.ByMarket["CRYPTO"].HitsGenerated, len(pushed))
	}

	// Reject the first BUY intent; re-scanning with the exact same latest bar must NOT spam a duplicate.
	_, err = gw.RejectIntent(ctx, pushed[0].IntentID, "test", "tester")
	if err != nil {
		t.Fatalf("reject intent: %v", err)
	}
	st2 := runner.ScanOnce(ctx)
	if st2.ByMarket["CRYPTO"].HitsGenerated != 0 || len(pushed) != 1 {
		t.Fatalf("expected same-bar dedup after rejection, got hits=%d pushed=%d",
			st2.ByMarket["CRYPTO"].HitsGenerated, len(pushed))
	}

	// Ingest a newer 1m bar and advance freshness tick -> runner should propose a fresh BUY intent.
	now = now.Add(time.Minute)
	lastPx := 50.0 + 1199.0*0.03 + 0.45
	_ = bars.IngestBar(market.Bar{
		Symbol:      "CRYPTO:SOL/USDT",
		Timeframe:   "1m",
		CloseTimeMS: base.Add(1201 * time.Minute).UnixMilli(),
		Open:        lastPx - 0.1,
		High:        lastPx + 0.15,
		Low:         lastPx - 0.15,
		Close:       lastPx,
		Volume:      320.0,
	})
	fg.RecordTick(market.MarketCrypto, "CRYPTO:SOL/USDT", now)
	st3 := runner.ScanOnce(ctx)
	if st3.ByMarket["CRYPTO"].HitsGenerated != 1 || len(pushed) != 2 {
		t.Fatalf("expected new bar to emit fresh BUY intent, got hits=%d pushed=%d note=%s",
			st3.ByMarket["CRYPTO"].HitsGenerated, len(pushed), st3.ByMarket["CRYPTO"].LastNote)
	}
}

func TestStrategyRunnerScansCustomWatchlistSymbols(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "runner_wl.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	fg.SetClock(func() time.Time { return now })
	bars := market.NewBarStore(market.DefaultRingCapacity, cal)
	svc := NewService(st, nil)
	gw := NewGateway(svc, led, fg, bars, cal)
	gw.SetClock(func() time.Time { return now })

	const customSym = "CRYPTO:DOGE/USDT"
	base := now.Add(-1200 * time.Minute)
	for i := 0; i < 1200; i++ {
		px := 0.20 + float64(i)*0.0002
		vol := 1000.0
		if i >= 1190 {
			vol = 3500.0
			px += 0.004
		}
		_ = bars.IngestBar(market.Bar{
			Symbol:      customSym,
			Timeframe:   "1m",
			CloseTimeMS: base.Add(time.Duration(i+1) * time.Minute).UnixMilli(),
			Open:        px - 0.0005,
			High:        px + 0.001,
			Low:         px - 0.001,
			Close:       px,
			Volume:      vol,
		})
	}
	fg.RecordTick(market.MarketCrypto, customSym, now)

	var pushed []ledger.OrderIntent
	runner := NewStrategyRunner(gw, 60*time.Second, func(it ledger.OrderIntent) {
		pushed = append(pushed, it)
	})
	runner.SetExtraSymbolsProvider(func(context.Context) []string {
		return []string{customSym}
	})

	res := runner.ScanOnce(ctx)
	if res.ByMarket["CRYPTO"].HitsGenerated != 1 || len(pushed) != 1 || pushed[0].Symbol != customSym {
		t.Fatalf("expected custom watchlist symbol %s to emit BUY intent, got hits=%d pushed=%+v note=%s",
			customSym, res.ByMarket["CRYPTO"].HitsGenerated, pushed, res.ByMarket["CRYPTO"].LastNote)
	}
}
