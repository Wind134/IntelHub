package diag

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	LevelWarn  = "WARN"
	LevelError = "ERROR"

	SourceServer        = "server"
	SourceClientWin     = "client_win"
	SourceClientAndroid = "client_android"

	defaultRingSize     = 500
	maxDetailRunes      = 400
	maxFileBytes        = 20 << 20 // 20 MB per daily JSONL file
	maxRetentionDays    = 7
	maxSamplesPerGroup  = 3
	defaultSummaryHours = 24
	maxSummaryHours     = 168
)

// Entry represents a single structured diagnostic warning or error record.
type Entry struct {
	TS        int64  `json:"ts"`
	Level     string `json:"level"`
	Source    string `json:"source"`
	Module    string `json:"module"`
	Code      string `json:"code"`
	Symbol    string `json:"symbol,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Detail    string `json:"detail"`
}

// GroupSummary aggregates repeated entries sharing (source, module, code).
type GroupSummary struct {
	Source  string  `json:"source"`
	Module  string  `json:"module"`
	Code    string  `json:"code"`
	Level   string  `json:"level"`
	Count   int     `json:"count"`
	FirstTS int64   `json:"first_ts"`
	LastTS  int64   `json:"last_ts"`
	Samples []Entry `json:"samples"`
}

// Summary is the aggregated diagnostic view returned by GET /api/v1/diag/summary.
type Summary struct {
	Hours       int            `json:"hours"`
	GeneratedAt int64          `json:"generated_at"`
	ErrorCount  int            `json:"error_count"`
	WarnCount   int            `json:"warn_count"`
	Groups      []GroupSummary `json:"groups"`
}

var (
	reBearer     = regexp.MustCompile(`(?i)\bbearer\s+[a-z0-9\-._~+/]+=*`)
	reSessionTok = regexp.MustCompile(`\bihs_[a-zA-Z0-9_\-]{8,}`)
	reURLCreds   = regexp.MustCompile(`(://[^/\s:@]+:)([^/\s@]+)(@)`)
	reKVQuoted   = regexp.MustCompile(`(?i)((?:"?(?:token|password|passwd|api_key|api-key|apikey|secret|authorization|access_token|refresh_token)"?)\s*[:=]\s*)"([^"]*)"`)
	reKVBare     = regexp.MustCompile(`(?i)\b(token|password|passwd|api_key|api-key|apikey|secret|authorization|access_token|refresh_token)\s*[:=]\s*([^\s,;&"'}\]]+)`)
)

// Redact strips sensitive credentials and truncates detail to <= 400 UTF-8 runes.
func Redact(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = reURLCreds.ReplaceAllString(s, "${1}[REDACTED]${3}")
	s = reBearer.ReplaceAllString(s, "Bearer [REDACTED]")
	s = reSessionTok.ReplaceAllString(s, "ihs_[REDACTED]")
	s = reKVQuoted.ReplaceAllString(s, `${1}"[REDACTED]"`)
	s = reKVBare.ReplaceAllString(s, "${1}=[REDACTED]")
	if utf8.RuneCountInString(s) > maxDetailRunes {
		r := []rune(s)
		s = string(r[:maxDetailRunes-1]) + "…"
	}
	return s
}

func normalizeEntry(e Entry, now time.Time) Entry {
	if e.TS <= 0 {
		e.TS = now.Unix()
	}
	lvl := strings.ToUpper(strings.TrimSpace(e.Level))
	if lvl != LevelError {
		lvl = LevelWarn
	}
	e.Level = lvl
	src := strings.ToLower(strings.TrimSpace(e.Source))
	switch src {
	case SourceClientWin, SourceClientAndroid:
	default:
		src = SourceServer
	}
	e.Source = src
	e.Module = truncateToken(strings.ToLower(strings.TrimSpace(e.Module)), 48)
	if e.Module == "" {
		e.Module = "general"
	}
	e.Code = truncateToken(strings.ToUpper(strings.TrimSpace(e.Code)), 64)
	if e.Code == "" {
		e.Code = "UNKNOWN"
	}
	e.Symbol = truncateToken(strings.TrimSpace(e.Symbol), 40)
	e.AccountID = truncateToken(strings.TrimSpace(e.AccountID), 48)
	if e.LatencyMS < 0 {
		e.LatencyMS = 0
	}
	e.Detail = Redact(e.Detail)
	return e
}

func truncateToken(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// Logger writes structured JSONL diagnostics with daily rotation and a bounded in-memory ring.
type Logger struct {
	mu      sync.Mutex
	logDir  string
	ring    []Entry
	ringCap int
	dayKey  string
	file    *os.File
	fileSz  int64
	nowFn   func() time.Time
}

// NewLogger creates a Logger. Pass empty logDir for in-memory only operation.
func NewLogger(logDir string) *Logger {
	return &Logger{
		logDir:  strings.TrimSpace(logDir),
		ringCap: defaultRingSize,
		ring:    make([]Entry, 0, defaultRingSize),
		nowFn:   func() time.Time { return time.Now().UTC() },
	}
}

// Close closes the active log file handle if any.
func (l *Logger) Close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
		l.dayKey = ""
		l.fileSz = 0
	}
}

// Record sanitizes and appends an Entry to the ring buffer and daily JSONL file.
func (l *Logger) Record(e Entry) {
	if l == nil {
		return
	}
	now := l.nowFn()
	e = normalizeEntry(e, now)

	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.ring) >= l.ringCap {
		copy(l.ring, l.ring[1:])
		l.ring[len(l.ring)-1] = e
	} else {
		l.ring = append(l.ring, e)
	}
	if l.logDir == "" {
		return
	}
	l.writeDiskLocked(e, now)
}

func (l *Logger) writeDiskLocked(e Entry, now time.Time) {
	day := now.UTC().Format("2006-01-02")
	if l.dayKey != day || l.file == nil {
		if l.file != nil {
			_ = l.file.Close()
			l.file = nil
		}
		if err := os.MkdirAll(l.logDir, 0o750); err != nil {
			return
		}
		l.pruneOldFilesLocked(now.UTC())
		p := filepath.Join(l.logDir, fmt.Sprintf("diag-%s.jsonl", day))
		f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
		if err != nil {
			return
		}
		var sz int64
		if fi, statErr := f.Stat(); statErr == nil {
			sz = fi.Size()
		}
		l.file = f
		l.fileSz = sz
		l.dayKey = day
	}
	if l.fileSz >= maxFileBytes {
		return
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	if n, werr := l.file.Write(raw); werr == nil {
		l.fileSz += int64(n)
	}
}

func (l *Logger) pruneOldFilesLocked(nowUTC time.Time) {
	entries, err := os.ReadDir(l.logDir)
	if err != nil {
		return
	}
	cutoff := nowUTC.AddDate(0, 0, -maxRetentionDays).Format("2006-01-02")
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if !strings.HasPrefix(name, "diag-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		day := strings.TrimSuffix(strings.TrimPrefix(name, "diag-"), ".jsonl")
		if len(day) == 10 && day < cutoff {
			_ = os.Remove(filepath.Join(l.logDir, name))
		}
	}
}

// Summarize aggregates diagnostic entries over the trailing hours window (clamped to [1, 168]).
func (l *Logger) Summarize(hours int) Summary {
	if hours <= 0 {
		hours = defaultSummaryHours
	}
	if hours > maxSummaryHours {
		hours = maxSummaryHours
	}
	now := time.Now().UTC()
	if l != nil {
		now = l.nowFn().UTC()
	}
	cutoff := now.Add(-time.Duration(hours) * time.Hour).Unix()
	sum := Summary{
		Hours:       hours,
		GeneratedAt: now.Unix(),
		Groups:      []GroupSummary{},
	}
	if l == nil {
		return sum
	}

	var items []Entry
	if l.logDir != "" {
		items = l.readWindowFromDisk(now, hours, cutoff)
	}
	if len(items) == 0 {
		l.mu.Lock()
		for _, e := range l.ring {
			if e.TS >= cutoff {
				items = append(items, e)
			}
		}
		l.mu.Unlock()
	}
	if len(items) == 0 {
		return sum
	}

	type groupKey struct{ source, module, code string }
	groups := make(map[groupKey]*GroupSummary)
	for _, e := range items {
		if e.Level == LevelError {
			sum.ErrorCount++
		} else {
			sum.WarnCount++
		}
		k := groupKey{source: e.Source, module: e.Module, code: e.Code}
		g := groups[k]
		if g == nil {
			g = &GroupSummary{
				Source:  e.Source,
				Module:  e.Module,
				Code:    e.Code,
				Level:   e.Level,
				FirstTS: e.TS,
				LastTS:  e.TS,
			}
			groups[k] = g
		}
		g.Count++
		if e.Level == LevelError {
			g.Level = LevelError
		}
		if e.TS < g.FirstTS {
			g.FirstTS = e.TS
		}
		if e.TS >= g.LastTS {
			g.LastTS = e.TS
		}
		g.Samples = append(g.Samples, e)
	}

	out := make([]GroupSummary, 0, len(groups))
	for _, g := range groups {
		sort.SliceStable(g.Samples, func(i, j int) bool {
			return g.Samples[i].TS > g.Samples[j].TS
		})
		if len(g.Samples) > maxSamplesPerGroup {
			g.Samples = g.Samples[:maxSamplesPerGroup]
		}
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return out[i].Level == LevelError
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].LastTS > out[j].LastTS
	})
	sum.Groups = out
	return sum
}

func (l *Logger) readWindowFromDisk(nowUTC time.Time, hours int, cutoff int64) []Entry {
	days := hours/24 + 2
	if days > maxRetentionDays+1 {
		days = maxRetentionDays + 1
	}
	var out []Entry
	for i := days - 1; i >= 0; i-- {
		day := nowUTC.AddDate(0, 0, -i).Format("2006-01-02")
		p := filepath.Join(l.logDir, fmt.Sprintf("diag-%s.jsonl", day))
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 16*1024), 64*1024)
		for sc.Scan() {
			var e Entry
			if json.Unmarshal(sc.Bytes(), &e) == nil && e.TS >= cutoff {
				out = append(out, e)
			}
		}
		_ = f.Close()
	}
	return out
}

// FormatMarkdown renders a Summary as a concise Markdown report ready to copy for review.
func FormatMarkdown(sum Summary) string {
	var b strings.Builder
	gen := time.Unix(sum.GeneratedAt, 0).UTC().Format("2006-01-02 15:04:05 UTC")
	fmt.Fprintf(&b, "# InformationHub 异常诊断报告（最近 %dh）\n\n", sum.Hours)
	fmt.Fprintf(&b, "- **生成时间**：%s\n", gen)
	fmt.Fprintf(&b, "- **总计**：`ERROR` %d 条 / `WARN` %d 条（共 %d 类）\n\n", sum.ErrorCount, sum.WarnCount, len(sum.Groups))
	if len(sum.Groups) == 0 {
		b.WriteString("过去时间窗口内未记录到异常或降级事件。\n")
		return b.String()
	}
	b.WriteString("## 异常分组排行\n\n")
	for idx, g := range sum.Groups {
		last := time.Unix(g.LastTS, 0).UTC().Format("01-02 15:04:05")
		fmt.Fprintf(&b, "%d. **[%s] %s / %s / `%s`** — %d 次（最近 `%s` UTC）\n",
			idx+1, g.Level, g.Source, g.Module, g.Code, g.Count, last)
		for _, sm := range g.Samples {
			ts := time.Unix(sm.TS, 0).UTC().Format("15:04:05")
			meta := make([]string, 0, 3)
			if sm.Symbol != "" {
				meta = append(meta, "sym="+sm.Symbol)
			}
			if sm.AccountID != "" {
				meta = append(meta, "acct="+sm.AccountID)
			}
			if sm.LatencyMS > 0 {
				meta = append(meta, fmt.Sprintf("%dms", sm.LatencyMS))
			}
			metaStr := ""
			if len(meta) > 0 {
				metaStr = " (" + strings.Join(meta, ", ") + ")"
			}
			fmt.Fprintf(&b, "   - `%s`%s: %s\n", ts, metaStr, sm.Detail)
		}
	}
	return b.String()
}

var (
	defaultMu     sync.RWMutex
	defaultLogger = NewLogger("")
)

// InitDefault replaces the process-wide diagnostic logger with one persisting into logDir.
func InitDefault(logDir string) *Logger {
	next := NewLogger(logDir)
	defaultMu.Lock()
	prev := defaultLogger
	defaultLogger = next
	defaultMu.Unlock()
	if prev != nil {
		prev.Close()
	}
	return next
}

// Default returns the active process-wide diagnostic logger.
func Default() *Logger {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultLogger
}

func Record(e Entry) { Default().Record(e) }

func Warn(module, code, detail string) {
	Record(Entry{Level: LevelWarn, Source: SourceServer, Module: module, Code: code, Detail: detail})
}

func Error(module, code, detail string) {
	Record(Entry{Level: LevelError, Source: SourceServer, Module: module, Code: code, Detail: detail})
}

func Summarize(hours int) Summary { return Default().Summarize(hours) }
