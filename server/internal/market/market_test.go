package market

import (
	"errors"
	"testing"
	"time"
)

func TestNormalizeSymbolAcrossFourMarkets(t *testing.T) {
	cases := []struct {
		in       string
		wantSym  string
		wantMkt  Market
		wantCode string
	}{
		{"600519.sh", "CN:600519.SH", MarketCN, "600519.SH"},
		{"CN:000001", "CN:000001.SZ", MarketCN, "000001.SZ"},
		{"CN:510300", "CN:510300.SH", MarketCN, "510300.SH"},
		{"CN:159915", "CN:159915.SZ", MarketCN, "159915.SZ"},
		{"700.hk", "HK:00700.HK", MarketHK, "00700.HK"},
		{"HK:09988.HK", "HK:09988.HK", MarketHK, "09988.HK"},
		{"aapl.us", "US:AAPL.US", MarketUS, "AAPL.US"},
		{"US:NVDA", "US:NVDA.US", MarketUS, "NVDA.US"},
		{"btc/usdt", "CRYPTO:BTC/USDT", MarketCrypto, "BTC/USDT"},
		{"BTC/USDT:USDT", "CRYPTO:BTC/USDT", MarketCrypto, "BTC/USDT"},
		{"CRYPTO:SOLUSDT", "CRYPTO:SOL/USDT", MarketCrypto, "SOL/USDT"},
		{"CRYPTO:BTCUSDT", "CRYPTO:BTC/USDT", MarketCrypto, "BTC/USDT"},
		{"CRYPTO:ETH-USDT", "CRYPTO:ETH/USDT", MarketCrypto, "ETH/USDT"},
		{"CRYPTO:SOL", "CRYPTO:SOL/USDT", MarketCrypto, "SOL/USDT"},
		{"CRYPTO:ETHBTC", "CRYPTO:ETH/BTC", MarketCrypto, "ETH/BTC"},
		{"CRYPTO:STETH", "CRYPTO:STETH/USDT", MarketCrypto, "STETH/USDT"},
		{"CRYPTO:PYUSD", "CRYPTO:PYUSD/USDT", MarketCrypto, "PYUSD/USDT"},
		{"CRYPTO:CBBTC", "CRYPTO:CBBTC/USDT", MarketCrypto, "CBBTC/USDT"},
	}
	for _, tc := range cases {
		sym, mkt, code, err := NormalizeSymbol(tc.in)
		if err != nil {
			t.Fatalf("NormalizeSymbol(%q) failed: %v", tc.in, err)
		}
		if sym != tc.wantSym || mkt != tc.wantMkt || code != tc.wantCode {
			t.Fatalf("NormalizeSymbol(%q) = (%q,%q,%q), want (%q,%q,%q)", tc.in, sym, mkt, code, tc.wantSym, tc.wantMkt, tc.wantCode)
		}
	}

	if _, _, _, err := NormalizeSymbol("AAPL"); err == nil {
		t.Fatalf("expected ambiguous bare ticker without prefix to fail")
	}
}

func TestCalendarDSTAndSessions(t *testing.T) {
	cal := NewCalendar()

	// Summer EDT (UTC-4): 13:35 UTC = 09:35 EDT (open)
	summerOpen := time.Date(2026, 7, 15, 13, 35, 0, 0, time.UTC)
	if !cal.IsTradingSession(MarketUS, summerOpen) {
		t.Fatalf("expected US regular session open during EDT at %v", summerOpen)
	}
	// Winter EST (UTC-5): 13:35 UTC = 08:35 EST (closed), 14:35 UTC = 09:35 EST (open)
	winterPre := time.Date(2026, 12, 18, 13, 35, 0, 0, time.UTC)
	if cal.IsTradingSession(MarketUS, winterPre) {
		t.Fatalf("expected US market closed at 08:35 EST (%v)", winterPre)
	}
	winterOpen := time.Date(2026, 12, 18, 14, 35, 0, 0, time.UTC)
	if !cal.IsTradingSession(MarketUS, winterOpen) {
		t.Fatalf("expected US market open at 09:35 EST (%v)", winterOpen)
	}

	// Holiday injection
	cal.SetHoliday(MarketCN, "2026-10-01", true)
	cnHoliday := time.Date(2026, 10, 1, 2, 0, 0, 0, time.UTC) // 10:00 CST
	if cal.IsTradingSession(MarketCN, cnHoliday) {
		t.Fatalf("expected CN holiday to close session")
	}
}

func TestBarStoreRingIdempotentAndMultiTimeframe(t *testing.T) {
	cal := NewCalendar()
	store := NewBarStore(12, cal)

	base := time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC) // 09:30 EST
	// Ingest 10 bars (09:31 .. 09:40 EST) out of order and duplicate-update bar #3
	for i := 1; i <= 10; i++ {
		err := store.IngestBar(Bar{
			Symbol:      "us:nvda.us",
			CloseTimeMS: base.Add(time.Duration(i) * time.Minute).UnixMilli(),
			Open:        100 + float64(i),
			High:        102 + float64(i),
			Low:         99 + float64(i),
			Close:       101 + float64(i),
			Volume:      1000,
		})
		if err != nil {
			t.Fatalf("IngestBar(%d): %v", i, err)
		}
	}
	// Idempotent correction of bar #3
	if err := store.IngestBar(Bar{
		Symbol:      "US:NVDA.US",
		CloseTimeMS: base.Add(3 * time.Minute).UnixMilli(),
		Open:        103,
		High:        120,
		Low:         102,
		Close:       104,
		Volume:      1500,
	}); err != nil {
		t.Fatalf("idempotent update failed: %v", err)
	}

	bars1m := store.ListBars("US:NVDA.US", 0)
	if len(bars1m) != 10 {
		t.Fatalf("expected 10 unique bars after idempotent update, got %d", len(bars1m))
	}

	bars5m, err := store.Synthesize("US:NVDA.US", "5m")
	if err != nil {
		t.Fatalf("Synthesize 5m: %v", err)
	}
	if len(bars5m) != 2 || bars5m[0].High != 120 || bars5m[0].Volume != 5500 {
		t.Fatalf("unexpected 5m bars: %+v", bars5m)
	}

	bars1d, err := store.Synthesize("US:NVDA.US", "1d")
	if err != nil || len(bars1d) != 1 || bars1d[0].Volume != 10500 {
		t.Fatalf("unexpected 1d bar: len=%d err=%v bars=%+v", len(bars1d), err, bars1d)
	}

	// Verify ring eviction respects capacity=12
	for i := 11; i <= 15; i++ {
		_ = store.IngestBar(Bar{
			Symbol:      "US:NVDA.US",
			CloseTimeMS: base.Add(time.Duration(i) * time.Minute).UnixMilli(),
			Open:        100,
			High:        101,
			Low:         99,
			Close:       100.5,
			Volume:      100,
		})
	}
	if got := len(store.ListBars("US:NVDA.US", 0)); got != 12 {
		t.Fatalf("expected ring capped at 12, got %d", got)
	}
}

func TestFreshnessGuardIsolatesMarkets(t *testing.T) {
	cal := NewCalendar()
	fg := NewFreshnessGuard(cal)

	// Pick a timestamp when US is open (14:35 UTC = 09:35 EST) & CRYPTO is 24/7, while CN/HK are closed.
	now := time.Date(2026, 12, 18, 14, 35, 0, 0, time.UTC)
	fg.SetClock(func() time.Time { return now })

	// Record fresh US tick 20s ago, stale CRYPTO tick 45s ago (>30s threshold).
	fg.RecordTick(MarketUS, "US:AAPL.US", now.Add(-20*time.Second))
	fg.RecordTick(MarketCrypto, "CRYPTO:BTC/USDT", now.Add(-45*time.Second))

	if err := fg.CheckOpenAndFresh(MarketUS); err != nil {
		t.Fatalf("expected US market fresh even though CRYPTO is stale, got %v", err)
	}
	if err := fg.CheckOpenAndFresh(MarketCrypto); !errors.Is(err, ErrMarketStale) {
		t.Fatalf("expected CRYPTO market stale (>30s), got %v", err)
	}
	if err := fg.CheckOpenAndFresh(MarketCN); !errors.Is(err, ErrMarketClosed) {
		t.Fatalf("expected CN market closed at 22:35 CST, got %v", err)
	}

	// Now make US tick expire >90s -> US turns STALE, while if CRYPTO recovers, CRYPTO is FRESH.
	now = now.Add(80 * time.Second) // US age = 100s > 90s
	fg.RecordTick(MarketCrypto, "CRYPTO:BTC/USDT", now.Add(-5*time.Second))
	if err := fg.CheckOpenAndFresh(MarketUS); !errors.Is(err, ErrMarketStale) {
		t.Fatalf("expected US stale after 100s, got %v", err)
	}
	if err := fg.CheckOpenAndFresh(MarketCrypto); err != nil {
		t.Fatalf("expected CRYPTO fresh independently of US, got %v", err)
	}
}
