package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiagLogger_RedactAndSummarize(t *testing.T) {
	dir := t.TempDir()
	baseNow := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	// Seed an expired file (9 days ago) and a retained file (2 days ago).
	oldFile := filepath.Join(dir, "diag-"+baseNow.AddDate(0, 0, -9).Format("2006-01-02")+".jsonl")
	keepFile := filepath.Join(dir, "diag-"+baseNow.AddDate(0, 0, -2).Format("2006-01-02")+".jsonl")
	if err := os.WriteFile(oldFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keepFile, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	lg := NewLogger(dir)
	defer lg.Close()
	lg.nowFn = func() time.Time { return baseNow }

	secretDetail := `Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secret token=abc123 password="myPassword!" api_key=sk-999 secret=xyz999 ihs_1234567890abcdef https://user:pass123@example.com/api ` + strings.Repeat("x", 450)
	lg.Record(Entry{
		Level:  LevelWarn,
		Source: SourceServer,
		Module: "feeder",
		Code:   "FEEDER_SOURCE_FAIL",
		Symbol: "US:AAPL.US",
		Detail: secretDetail,
	})
	lg.Record(Entry{
		Level:  LevelWarn,
		Source: SourceServer,
		Module: "feeder",
		Code:   "FEEDER_SOURCE_FAIL",
		Symbol: "US:NVDA.US",
		Detail: "yahoo timeout",
	})
	lg.Record(Entry{
		Level:     LevelError,
		Source:    SourceServer,
		Module:    "reconciler",
		Code:      "RECONCILE_DRIFT",
		AccountID: "futu_sim",
		Detail:    "drift detected",
	})
	lg.Record(Entry{
		Level:  LevelWarn,
		Source: SourceClientAndroid,
		Module: "capital_store",
		Code:   "QUOTE_ERR",
		Detail: "network reset",
	})

	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("expected expired diag file %s to be pruned", oldFile)
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("expected recent diag file %s to be retained: %v", keepFile, err)
	}

	sum := lg.Summarize(24)
	if sum.ErrorCount != 1 || sum.WarnCount != 3 {
		t.Fatalf("unexpected counts: err=%d warn=%d", sum.ErrorCount, sum.WarnCount)
	}
	if len(sum.Groups) != 3 {
		t.Fatalf("expected 3 groups, got %d", len(sum.Groups))
	}
	// ERROR group must sort first.
	if sum.Groups[0].Code != "RECONCILE_DRIFT" || sum.Groups[0].Level != LevelError {
		t.Fatalf("expected ERROR group first, got %+v", sum.Groups[0])
	}
	// Next highest count WARN group.
	if sum.Groups[1].Code != "FEEDER_SOURCE_FAIL" || sum.Groups[1].Count != 2 {
		t.Fatalf("expected FEEDER_SOURCE_FAIL count=2 second, got %+v", sum.Groups[1])
	}

	for _, sample := range sum.Groups[1].Samples {
		for _, leak := range []string{"eyJhbGci", "abc123", "myPassword!", "sk-999", "xyz999", "1234567890abcdef", "pass123"} {
			if strings.Contains(sample.Detail, leak) {
				t.Fatalf("secret leaked in redacted detail (%q): %s", leak, sample.Detail)
			}
		}
		if len([]rune(sample.Detail)) > maxDetailRunes {
			t.Fatalf("expected truncated detail <= %d runes, got %d", maxDetailRunes, len([]rune(sample.Detail)))
		}
	}

	md := FormatMarkdown(sum)
	if !strings.Contains(md, "RECONCILE_DRIFT") || !strings.Contains(md, "FEEDER_SOURCE_FAIL") || !strings.Contains(md, "client_android") {
		t.Fatalf("markdown report missing expected sections:\n%s", md)
	}
}
