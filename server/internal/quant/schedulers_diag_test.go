package quant

import (
	"context"
	"path/filepath"
	"testing"

	"intel-hub/internal/diag"
	"intel-hub/internal/ledger"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func forwardSkipCount(hours int) int {
	sum := diag.Summarize(hours)
	for _, g := range sum.Groups {
		if g.Code == "FORWARD_SKIP" {
			return g.Count
		}
	}
	return 0
}

func TestFreezeEventSignal_MacroHeadlineDoesNotWarnAndAliasMissingPriceWarns(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "forward_diag.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("migrate ledger: %v", err)
	}
	gw := &Gateway{ledger: led}

	before := forwardSkipCount(24)

	macroEv := &model.IntelEvent{
		EventCode:  "EVT-MACRO-1",
		Category:   "finance",
		Score:      8,
		SourceName: "wscn-global",
		ZhTitle:    "波斯湾一LNG运输船遭不明抛射物击中",
	}
	if ok := FreezeEventSignalWithOptions(ctx, gw, macroEv, DefaultKnownSymbols(), nil); ok {
		t.Fatalf("expected macro headline without ticker to be skipped")
	}
	if afterMacro := forwardSkipCount(24); afterMacro != before {
		t.Fatalf("expected no FORWARD_SKIP diag warn for symbol-less macro headline, before=%d after=%d", before, afterMacro)
	}

	aliasEv := &model.IntelEvent{
		EventCode:  "EVT-TSLA-1",
		Category:   "finance",
		Score:      8,
		SourceName: "wscn-global",
		ZhTitle:    "特斯拉发布新车型计划",
	}
	if ok := FreezeEventSignalWithOptions(ctx, gw, aliasEv, DefaultKnownSymbols(), nil); ok {
		t.Fatalf("expected event without reference price to be skipped")
	}
	if afterAlias := forwardSkipCount(24); afterAlias != before+1 {
		t.Fatalf("expected 1 FORWARD_SKIP diag warn when extracted symbol lacks price, before=%d after=%d", before, afterAlias)
	}
}
