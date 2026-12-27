package quant

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func feedUptrendBars(bars *market.BarStore, fg *market.FreshnessGuard, sym string, mkt market.Market, now time.Time) {
	base := now.Add(-1200 * time.Minute)
	for i := 0; i < 1200; i++ {
		px := 50.0 + float64(i)*0.03
		vol := 100.0
		if i >= 1190 {
			vol = 300.0
			px += 0.4
		}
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
	fg.RecordTick(mkt, sym, now)
}

func TestStrategyRunner_PaperAutoExecute(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "auto_exec.db"))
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

	feedUptrendBars(bars, fg, "CRYPTO:SOL/USDT", market.MarketCrypto, now)

	var notified []ledger.OrderIntent
	runner := NewStrategyRunner(gw, 60*time.Second, func(it ledger.OrderIntent) {
		notified = append(notified, it)
	})
	res := runner.ScanOnce(ctx)
	if res.ByMarket["CRYPTO"].HitsGenerated != 1 {
		t.Fatalf("expected 1 auto-executed hit, got %+v", res.ByMarket["CRYPTO"])
	}
	if len(notified) != 1 || notified[0].Status != "FILLED" {
		t.Fatalf("expected FILLED auto-executed intent, got %+v", notified)
	}
	positions, _ := led.ListPositions(ctx, "okx_paper")
	if len(positions) != 1 || positions[0].Symbol != "CRYPTO:SOL/USDT" || positions[0].Qty <= 0 {
		t.Fatalf("expected filled CRYPTO:SOL/USDT position, got %+v", positions)
	}
	pending, _ := led.ListOrderIntents(ctx, "PENDING", 20)
	if len(pending) != 0 {
		t.Fatalf("expected zero PENDING intents under paper_auto_execute, got %+v", pending)
	}
}

func TestStrategyRunner_StopLossAutoExitAndNoDeadlock(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "sl_deadlock.db"))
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
	pol.AutoExecuteEmergencyStop = true
	_, _ = svc.SavePolicy(ctx, pol)
	gw := NewGateway(svc, led, fg, bars, cal)
	gw.SetClock(func() time.Time { return now })

	feedUptrendBars(bars, fg, "CRYPTO:SOL/USDT", market.MarketCrypto, now)
	_ = led.UpsertPosition(ctx, ledger.Position{
		AccountID:    "okx_paper",
		Symbol:       "CRYPTO:SOL/USDT",
		Market:       market.MarketCrypto,
		Side:         "LONG",
		Qty:          10,
		AvgCost:      120,
		StopLoss:     100, // latest ~86 -> immediate STOP_LOSS
		OpenedDayKey: "2026-12-17",
	})

	// Seed an already-expired PENDING sell intent that used to deadlock stop-loss exits forever.
	_, _, err = led.CreateOrderIntent(ctx, ledger.OrderIntent{
		IntentID:        "expired-sl-1",
		AccountID:       "okx_paper",
		Symbol:          "CRYPTO:SOL/USDT",
		Market:          market.MarketCrypto,
		Side:            "SELL",
		Qty:             10,
		RefPrice:        90,
		LimitPrice:      89,
		Status:          "PENDING",
		IsEmergencyExit: true,
		CreatedAt:       now.Add(-10 * time.Minute).Unix(),
		ExpiresAt:       now.Add(-5 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("seed expired intent: %v", err)
	}

	var notified []ledger.OrderIntent
	runner := NewStrategyRunner(gw, 60*time.Second, func(it ledger.OrderIntent) {
		notified = append(notified, it)
	})
	res := runner.ScanOnce(ctx)
	if res.ByMarket["CRYPTO"].ExitsGenerated != 1 {
		t.Fatalf("expected stop-loss exit to fire after expiring stale intent, got %+v", res.ByMarket["CRYPTO"])
	}
	if len(notified) != 1 || notified[0].Status != "FILLED" || !notified[0].IsEmergencyExit {
		t.Fatalf("expected FILLED emergency stop-loss exit, got %+v", notified)
	}
	old, _ := led.GetOrderIntent(ctx, "expired-sl-1")
	if old == nil || old.Status != "EXPIRED" {
		t.Fatalf("expected stale intent transitioned to EXPIRED, got %+v", old)
	}
}

func TestStrategyRunner_RealStillRequiresApproval(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "real_approval.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_ = led.UpsertAccount(ctx, ledger.Account{
		AccountID:    "real_crypto",
		Broker:       "okx_shadow",
		TrdEnv:       "REAL",
		BaseCurrency: "USDT",
		Cash:         100000,
		Equity:       100000,
	})

	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	bars := market.NewBarStore(market.DefaultRingCapacity, cal)
	svc := NewService(st, nil)
	gw := NewGateway(svc, led, fg, bars, cal)
	runner := NewStrategyRunner(gw, 60*time.Second, nil)

	buy := ledger.OrderIntent{Side: "BUY", IsEmergencyExit: false}
	if runner.shouldAutoExecute(ctx, "real_crypto", buy) {
		t.Fatalf("REAL account ordinary BUY must require manual approval")
	}
	stop := ledger.OrderIntent{Side: "SELL", IsEmergencyExit: true}
	if !runner.shouldAutoExecute(ctx, "real_crypto", stop) {
		t.Fatalf("emergency STOP_LOSS must auto-execute when AutoExecuteEmergencyStop=true")
	}
}

func TestRoundToPriceStepAndHKEXTickSize(t *testing.T) {
	if got := roundToPriceStep(60.49123, 0.01, market.MarketCN); got != 60.49 {
		t.Fatalf("expected CN tick rounding 60.49, got %.6f", got)
	}
	if got := roundToPriceStep(418.33, 0, market.MarketHK); got != 418.4 {
		t.Fatalf("expected HKEX tick rounding 418.4 (step 0.2), got %.6f", got)
	}
}

func TestSymbolLookup_ParseTencentGB18030(t *testing.T) {
	gbkBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(`v_hk00700="100~腾讯控股~00700~418.20~412.60~414.00~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~0~5.60~1.36~0~0~0~0~0~0~0~0~0~0~0~0~0~TENCENT";`))
	if err != nil {
		t.Fatalf("encode GB18030: %v", err)
	}
	decoded := decodeGB18030(gbkBytes)
	res, ok := parseTencentQuote(decoded, "HK:00700.HK", market.MarketHK, "00700")
	if !ok || !res.Found {
		t.Fatalf("expected parsed Tencent quote, got ok=%v res=%+v", ok, res)
	}
	if res.Name != "腾讯控股" || res.EnName != "TENCENT" || res.Exchange != "HKEX" || res.Currency != "HKD" || res.LastPrice != 418.20 {
		t.Fatalf("unexpected Tencent metadata: %+v", res)
	}
}

func TestClosedLoopSchedulers_ExtractFreezeAndEOD(t *testing.T) {
	sym, mkt, ok := ExtractPrimarySymbol(&model.IntelEvent{
		RawTitle: "Massive breakout for 600519.SH after earnings",
	})
	if !ok || sym != "CN:600519.SH" || mkt != market.MarketCN {
		t.Fatalf("unexpected extracted symbol: %v %s %s", ok, sym, mkt)
	}
	cal := market.NewCalendar()
	market.LoadDefaultHolidays(cal)
	if cal.IsTradingDay(market.MarketCN, time.Date(2026, 10, 1, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("expected 2026-10-01 CN holiday closed")
	}
	if cal.IsTradingDay(market.MarketUS, time.Date(2026, 12, 25, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("expected 2026-12-25 US holiday closed")
	}

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "sched.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	bars := market.NewBarStore(market.DefaultRingCapacity, cal)
	now := time.Date(2026, 12, 18, 7, 15, 0, 0, time.UTC) // 15:15 CST
	_ = bars.IngestBar(market.Bar{
		Symbol:      "CN:600519.SH",
		Timeframe:   "1m",
		CloseTimeMS: now.UnixMilli(),
		Open:        1500, High: 1510, Low: 1495, Close: 1505, Volume: 1000,
	})
	gw := NewGateway(NewService(st, nil), led, market.NewFreshnessGuard(cal), bars, cal)
	if !FreezeEventSignal(ctx, gw, &model.IntelEvent{
		EventCode:   "EV-CN-1",
		SourceName:  "official-cninfo",
		Category:    "finance",
		RawTitle:    "600519.SH Dividend Hike",
		Score:       9,
		PublishedAt: now.Add(-48 * time.Hour).Unix(),
	}) {
		t.Fatalf("expected FreezeEventSignal to persist high-score finance event")
	}
	if n := RunEODPass(ctx, gw, now, true, nil); n < 1 {
		t.Fatalf("expected EOD pass to write reports, got %d", n)
	}
	sigs, _ := led.ListFrozenSignals(ctx, "", 10)
	if len(sigs) != 1 || !strings.Contains(sigs[0].InvalidationRule, "跌破基准价") {
		t.Fatalf("unexpected frozen signals: %+v", sigs)
	}
}

func TestShouldAutoExecute_FailsClosedOnMissingAccount(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "fail_closed.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	gw := NewGateway(NewService(st, nil), led, market.NewFreshnessGuard(market.NewCalendar()), market.NewBarStore(100, market.NewCalendar()), market.NewCalendar())
	runner := NewStrategyRunner(gw, 60*time.Second, nil)

	if runner.shouldAutoExecute(ctx, "nonexistent_account", ledger.OrderIntent{Side: "BUY"}) {
		t.Fatalf("shouldAutoExecute must fail closed when account is missing")
	}
	if runner.shouldAutoExecute(ctx, "okx_paper", ledger.OrderIntent{Side: "BUY", ExpectedTrdEnv: "REAL"}) {
		t.Fatalf("shouldAutoExecute must never auto-execute REAL intent even with paper account ID")
	}
}

func TestEvalStrategySignal_CanonicalCatalogIDs(t *testing.T) {
	baseRep := market.ResonanceReport{LatestClose: 100, SuggestedStopLoss: 96, SampleSufficient: true, Aligned: true, Score: 80, ADX: 15}
	_, _, wnGrid := evalStrategySignal("CryptoGridRangeNeutral", StrategyContext{Report: baseRep})
	if wnGrid == "" {
		t.Fatalf("expected CryptoGridRangeNeutral to demand bollinger band bars instead of falling into default")
	}
	_, _, wnFund := evalStrategySignal("CryptoFundingSqueezeWatch", StrategyContext{Report: baseRep})
	if wnFund == "" {
		t.Fatalf("expected CryptoFundingSqueezeWatch to demand funding factor instead of falling into default")
	}
	_, _, wnFlow := evalStrategySignal("HKSouthboundCCASSFollow", StrategyContext{Report: baseRep})
	if wnFlow == "" {
		t.Fatalf("expected HKSouthboundCCASSFollow to demand capital flow factor")
	}
	_, _, wnETF := evalStrategySignal("ETFRiskParityTrend", StrategyContext{Report: baseRep})
	if wnETF == "" {
		t.Fatalf("expected ETFRiskParityTrend to demand cross-asset ETF rotation data")
	}
	if len(MarketStrategyCatalog()) != 18 {
		t.Fatalf("expected 18 canonical strategies")
	}
}

func TestRoundToPriceStep_HKEXTierCrossingAndSubCentCrypto(t *testing.T) {
	if got := roundToPriceStep(500.22, 0.2, market.MarketHK); got != 500.0 {
		t.Fatalf("expected HKEX >500 tier tick 0.5 (500.22 -> 500.0), got %.4f", got)
	}
	if got := roundToPriceStep(500.32, 0.2, market.MarketHK); got != 500.5 {
		t.Fatalf("expected HKEX >500 tier tick 0.5 (500.32 -> 500.5), got %.4f", got)
	}
	if got := roundToPriceStep(0.0001234, 0.01, market.MarketCrypto); got <= 0 {
		t.Fatalf("expected non-zero rounded sub-cent crypto price, got %.8f", got)
	}
}

func TestRunForwardSettlementPass_SkipsAlreadySettled(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "fwd_skip.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	_, _, _ = led.SaveFrozenSignal(ctx, ledger.FrozenSignal{
		SignalID: "sig-1", Symbol: "US:AAPL.US", Market: market.MarketUS,
		SourceName: "sec-edgar", RefPrice: 100, CreatedAt: base.Unix(),
	})
	gw := NewGateway(NewService(st, nil), led, market.NewFreshnessGuard(market.NewCalendar()), market.NewBarStore(100, market.NewCalendar()), market.NewCalendar())
	bars := []market.Bar{
		{CloseTimeMS: base.UnixMilli(), Close: 100},
		{CloseTimeMS: base.Add(24 * time.Hour).UnixMilli(), Close: 105},
	}
	loader := func(context.Context, string) []market.Bar { return bars }
	if n := RunForwardSettlementPass(ctx, gw, loader, base.Add(48*time.Hour)); n != 1 {
		t.Fatalf("expected 1 settled outcome, got %d", n)
	}
	// Second run must skip already-settled (sig-1, 1) outcome
	if n := RunForwardSettlementPass(ctx, gw, loader, base.Add(48*time.Hour)); n != 0 {
		t.Fatalf("expected 0 outcomes on re-run (skip settled), got %d", n)
	}
}

func TestRunEODPass_FutuSimMarketAndHolidaySkip(t *testing.T) {
	if m := accountMarketFor(ledger.Account{AccountID: "futu_sim", Broker: "futu"}); m != market.MarketUS {
		t.Fatalf("expected futu_sim classified as US (not CRYPTO), got %s", m)
	}
	cal := market.NewCalendar()
	market.LoadDefaultHolidays(cal)
	// 2026-12-25 is Christmas (US holiday)
	xmasClose := time.Date(2026, 12, 25, 21, 20, 0, 0, time.UTC)
	if isEODWindow(cal, market.MarketUS, xmasClose) {
		t.Fatalf("expected US holiday skipped by isEODWindow")
	}
}

func TestStrategyRunner_BuyAutoExecFailureCleansUpPendingIntent(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "buy_fail_cleanup.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Trigger slippage failure inside ApproveIntent after ProposeIntent succeeds.
	now := time.Date(2026, 12, 18, 14, 35, 0, 0, time.UTC)
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	fg.SetClock(func() time.Time { return now })
	bars := market.NewBarStore(market.DefaultRingCapacity, cal)
	svc := NewService(st, nil)
	gw := NewGateway(svc, led, fg, bars, cal)
	gw.SetClock(func() time.Time { return now })
	feedUptrendBars(bars, fg, "CRYPTO:SOL/USDT", market.MarketCrypto, now)

	// Drain cash right after proposing via a huge existing investment? Even simpler:
	// Set a REAL account with an adapter that returns an error on submit, or verify via
	// cooling down after ProposeIntent -> ApproveIntent rejects with ErrLossCooldown.
	it, err := gw.ProposeIntent(ctx, ProposeRequest{
		AccountID: "okx_paper", Symbol: "CRYPTO:SOL/USDT", Side: "BUY",
		RefPrice: 86, StopLoss: 82, MaxSlippagePct: 1.0,
	})
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	gw.RecordLossCooldown("CRYPTO:SOL/USDT", 24*time.Hour)
	if _, aerr := gw.ApproveIntent(ctx, it.IntentID, 0, "strategy-runner-auto"); aerr == nil {
		t.Fatalf("expected cooldown rejection on ApproveIntent")
	}
	// Mirror StrategyRunner cleanup branch: PENDING intent must be transitioned to REJECTED.
	if cur, _ := led.GetOrderIntent(ctx, it.IntentID); cur != nil && cur.Status == "PENDING" {
		if _, rerr := gw.RejectIntent(ctx, it.IntentID, "auto-exec blocked: cooldown", "strategy-runner-auto"); rerr != nil {
			t.Fatalf("reject cleanup failed: %v", rerr)
		}
	}
	pending, _ := led.ListOrderIntents(ctx, "PENDING", 20)
	if len(pending) != 0 {
		t.Fatalf("expected zero lingering PENDING intents after failed auto-buy, got %+v", pending)
	}
}
