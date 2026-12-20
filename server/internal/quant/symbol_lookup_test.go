package quant

import (
	"testing"

	"intel-hub/internal/market"
)

func TestNormalizeLookupInput_AutoAndExplicit(t *testing.T) {
	cases := []struct {
		raw       string
		hint      string
		wantCanon string
		wantMkt   market.Market
		wantCode  string
	}{
		{"600519", "", "CN:600519.SH", market.MarketCN, "600519"},
		{"600519", "auto", "CN:600519.SH", market.MarketCN, "600519"},
		{"000001", "auto", "CN:000001.SZ", market.MarketCN, "000001"},
		{"300750", "cn", "CN:300750.SZ", market.MarketCN, "300750"},
		{"sh600519", "auto", "CN:600519.SH", market.MarketCN, "600519"},
		{"600519.SH", "", "CN:600519.SH", market.MarketCN, "600519"},
		{"00700", "auto", "HK:00700.HK", market.MarketHK, "00700"},
		{"700", "auto", "HK:00700.HK", market.MarketHK, "00700"},
		{"hk00700", "auto", "HK:00700.HK", market.MarketHK, "00700"},
		{"00700.HK", "", "HK:00700.HK", market.MarketHK, "00700"},
		{"NVDA", "auto", "US:NVDA.US", market.MarketUS, "NVDA"},
		{"BRK.B", "us", "US:BRK.B.US", market.MarketUS, "BRK.B"},
		{"SOL/USDT", "auto", "CRYPTO:SOL/USDT", market.MarketCrypto, "SOL/USDT"},
		{"SOL-USDT", "auto", "CRYPTO:SOL/USDT", market.MarketCrypto, "SOL/USDT"},
		{"SOLUSDT", "auto", "CRYPTO:SOL/USDT", market.MarketCrypto, "SOL/USDT"},
		{"SOL", "crypto", "CRYPTO:SOL/USDT", market.MarketCrypto, "SOL/USDT"},
	}
	for _, tc := range cases {
		canon, mkt, code, err := normalizeLookupInput(tc.raw, tc.hint)
		if err != nil {
			t.Errorf("normalizeLookupInput(%q, %q) unexpected err: %v", tc.raw, tc.hint, err)
			continue
		}
		if canon != tc.wantCanon || mkt != tc.wantMkt || code != tc.wantCode {
			t.Errorf("normalizeLookupInput(%q, %q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.raw, tc.hint, canon, mkt, code, tc.wantCanon, tc.wantMkt, tc.wantCode)
		}
	}
}

func TestTencentAndYahooSymbolFormatting(t *testing.T) {
	if got := tencentCode(market.MarketCN, "CN:600519.SH", "600519"); got != "sh600519" {
		t.Fatalf("tencentCode CN SH = %q, want sh600519", got)
	}
	if got := tencentCode(market.MarketCN, "CN:600519.SH", "600519.SH"); got != "sh600519" {
		t.Fatalf("tencentCode CN SH with suffix = %q, want sh600519", got)
	}
	if got := tencentCode(market.MarketHK, "HK:00700.HK", "00700"); got != "hk00700" {
		t.Fatalf("tencentCode HK = %q, want hk00700", got)
	}
	if got := yahooSymbolForLookup("CN:600519.SH", market.MarketCN, "600519"); got != "600519.SS" {
		t.Fatalf("yahoo CN SH = %q, want 600519.SS", got)
	}
	if got := yahooSymbolForLookup("HK:00700.HK", market.MarketHK, "00700"); got != "0700.HK" {
		t.Fatalf("yahoo HK = %q, want 0700.HK", got)
	}
	if got := yahooSymbolForLookup("US:NVDA.US", market.MarketUS, "NVDA"); got != "NVDA" {
		t.Fatalf("yahoo US = %q, want NVDA", got)
	}
	if got := yahooSymbolForLookup("US:BRK.B.US", market.MarketUS, "BRK.B"); got != "BRK-B" {
		t.Fatalf("yahoo US BRK.B = %q, want BRK-B", got)
	}
}
