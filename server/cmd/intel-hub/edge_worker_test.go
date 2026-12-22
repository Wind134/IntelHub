package main

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"intel-hub/internal/model"
)

func TestSplitRawEventBatchesByBytesAndTruncatesUTF8(t *testing.T) {
	// 206 items with ~15KB summaries each would exceed 1MB if chunked solely by 100 items.
	summary15K := strings.Repeat("中", 5000) // 15,000 UTF-8 bytes
	items := make([]model.RawItem, 206)
	for i := range items {
		items[i] = model.RawItem{
			SourceName: "huxiu",
			SourceType: "rss",
			ExternalID: "id",
			Title:      "Test",
			Summary:    summary15K,
		}
	}
	batches := splitRawEventBatches(items, edgeRawEventBatchSize, edgeRawEventMaxBytes)
	if len(batches) < 6 {
		t.Fatalf("expected >= 6 byte-bounded batches, got %d", len(batches))
	}
	total := 0
	for i, b := range batches {
		total += len(b)
		raw, err := json.Marshal(map[string]any{"source_region": "cn", "items": b})
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > edgeRawEventMaxBytes {
			t.Fatalf("batch %d size %d exceeds max %d", i, len(raw), edgeRawEventMaxBytes)
		}
	}
	if total != 206 {
		t.Fatalf("total items = %d, want 206", total)
	}

	// Single oversized item (~210KB UTF-8) must be truncated cleanly on a rune boundary.
	huge := []model.RawItem{{
		SourceName: "huge",
		Title:      "Oversized",
		Summary:    strings.Repeat("闻", 70000),
	}}
	out := splitRawEventBatches(huge, edgeRawEventBatchSize, edgeRawEventMaxBytes)
	if len(out) != 1 || len(out[0]) != 1 {
		t.Fatalf("expected single truncated batch, got %d", len(out))
	}
	s := out[0][0].Summary
	if len(s) > edgeRawItemMaxSummaryBytes {
		t.Fatalf("summary bytes = %d, want <= %d", len(s), edgeRawItemMaxSummaryBytes)
	}
	if !utf8.ValidString(s) {
		t.Fatalf("truncated summary is not valid UTF-8")
	}
}
