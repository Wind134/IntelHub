package quant

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

func buildSyntheticBars(start time.Time, count int, startPx, dailyRet float64) []ETFDailyBar {
	out := make([]ETFDailyBar, 0, count)
	px := startPx
	d := start
	for len(out) < count {
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			d = d.AddDate(0, 0, 1)
			continue
		}
		// Add gentle alternating wiggle so volatility is non-zero and realistic.
		wiggle := 1.0 + dailyRet
		if len(out)%2 == 0 {
			wiggle += 0.004
		} else {
			wiggle -= 0.003
		}
		px *= wiggle
		out = append(out, ETFDailyBar{
			Date:   d.Format("2006-01-02"),
			Close:  px,
			Source: "test",
		})
		d = d.AddDate(0, 0, 1)
	}
	return out
}

func TestParseTencentETFQFQDaily(t *testing.T) {
	qfqJSON := `{"code":0,"data":{"sh510300":{"qfqday":[["2026-12-23","3.90","3.95","3.97","3.89","1000"],["2026-12-24","3.95","3.98","3.99","3.94","1100"]]}}}`
	bars, err := ParseTencentETFQFQDaily("CN:510300.SH", "sh510300", []byte(qfqJSON))
	if err != nil {
		t.Fatalf("parse qfqday failed: %v", err)
	}
	if len(bars) != 2 || bars[1].Date != "2026-12-24" || math.Abs(bars[1].Close-3.98) > 1e-6 || bars[1].Source != "tencent_qfq" {
		t.Fatalf("unexpected qfqday bars: %+v", bars)
	}

	// Dividend-free ETF (e.g. sh513180) returns `day` without `qfqday`.
	dayOnlyJSON := `{"code":0,"data":{"sh513180":{"day":[["2026-12-23","0.44","0.45","0.46","0.43","5000"],["2026-12-24","0.45","0.46","0.47","0.44","6000"]]}}}`
	dayBars, err := ParseTencentETFQFQDaily("CN:513180.SH", "sh513180", []byte(dayOnlyJSON))
	if err != nil {
		t.Fatalf("parse day-only failed: %v", err)
	}
	if len(dayBars) != 2 || math.Abs(dayBars[0].Close-0.45) > 1e-6 || dayBars[0].Source != "tencent_day" {
		t.Fatalf("unexpected day-only bars: %+v", dayBars)
	}
}

func TestEvaluateETFRiskParityTrend(t *testing.T) {
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)

	// 1) Bullish mixed universe: 1 trending risk ETF capped at 35%, remaining 65% to strongest bond ETF.
	series := map[string][]ETFDailyBar{}
	for _, m := range etfUniverse {
		if m.IsBond {
			ret := 0.0002
			if m.Symbol == "CN:511090.SH" {
				ret = 0.0012 // strongest bond
			}
			series[m.Symbol] = buildSyntheticBars(start, 75, 100, ret)
		} else if m.Symbol == "CN:513100.SH" {
			series[m.Symbol] = buildSyntheticBars(start, 75, 2.0, 0.004)
		} else {
			series[m.Symbol] = buildSyntheticBars(start, 75, 2.0, -0.003)
		}
	}
	weights, note := EvaluateETFRiskParityTrend(series)
	if math.Abs(weights["CN:513100.SH"]-0.35) > 1e-6 {
		t.Fatalf("expected 513100 capped at 35%%, got %+v", weights)
	}
	if math.Abs(weights["CN:511090.SH"]-0.65) > 1e-6 {
		t.Fatalf("expected 65%% bond fallback in 511090, got %+v", weights)
	}
	if !strings.Contains(note, "国债") {
		t.Fatalf("expected mixed bond note, got %q", note)
	}

	// 2) Full bear market: 100% into strongest bond ETF.
	bear := map[string][]ETFDailyBar{}
	for _, m := range etfUniverse {
		if m.IsBond {
			ret := 0.0002
			if m.Symbol == "CN:511010.SH" {
				ret = 0.0009
			}
			bear[m.Symbol] = buildSyntheticBars(start, 75, 100, ret)
		} else {
			bear[m.Symbol] = buildSyntheticBars(start, 75, 2.0, -0.004)
		}
	}
	bw, bnote := EvaluateETFRiskParityTrend(bear)
	if len(bw) != 1 || math.Abs(bw["CN:511010.SH"]-1.0) > 1e-6 {
		t.Fatalf("expected 100%% bond fallback in full bear, got %+v", bw)
	}
	if !strings.Contains(bnote, "避险") {
		t.Fatalf("expected defensive note, got %q", bnote)
	}
}

func TestEvaluateETFDualMomTop2BufferAndFallback(t *testing.T) {
	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	series := map[string][]ETFDailyBar{}
	for _, m := range etfUniverse {
		switch m.Symbol {
		case "CN:513100.SH":
			series[m.Symbol] = buildSyntheticBars(start, 75, 2.0, 0.006) // rank #1
		case "CN:513500.SH":
			series[m.Symbol] = buildSyntheticBars(start, 75, 2.0, 0.005) // rank #2
		case "CN:512890.SH":
			series[m.Symbol] = buildSyntheticBars(start, 75, 1.5, 0.0045) // rank #3 (in buffer!)
		case "CN:511260.SH":
			series[m.Symbol] = buildSyntheticBars(start, 75, 120, 0.001) // strongest bond
		default:
			if m.IsBond {
				series[m.Symbol] = buildSyntheticBars(start, 75, 100, 0.0001)
			} else {
				series[m.Symbol] = buildSyntheticBars(start, 75, 2.0, -0.003)
			}
		}
	}

	// Previous holdings include #3 (512890) and #1 (513100): buffer band must keep 512890!
	prev := map[string]float64{"CN:512890.SH": 0.5, "CN:513100.SH": 0.5}
	w, note := EvaluateETFDualMomTop2(series, prev)
	if math.Abs(w["CN:513100.SH"]-0.5) > 1e-6 || math.Abs(w["CN:512890.SH"]-0.5) > 1e-6 {
		t.Fatalf("expected buffer band to retain 512890 + 513100, got %+v", w)
	}
	if !strings.Contains(note, "2 只") {
		t.Fatalf("unexpected note: %q", note)
	}

	// Only 1 risk ETF trending -> 50% risk + 50% bond fallback.
	partial := map[string][]ETFDailyBar{}
	for _, m := range etfUniverse {
		if m.Symbol == "CN:518880.SH" {
			partial[m.Symbol] = buildSyntheticBars(start, 75, 5.0, 0.005)
		} else if m.Symbol == "CN:511090.SH" {
			partial[m.Symbol] = buildSyntheticBars(start, 75, 120, 0.001)
		} else if m.IsBond {
			partial[m.Symbol] = buildSyntheticBars(start, 75, 100, 0.0002)
		} else {
			partial[m.Symbol] = buildSyntheticBars(start, 75, 2.0, -0.004)
		}
	}
	pw, pnote := EvaluateETFDualMomTop2(partial, nil)
	if math.Abs(pw["CN:518880.SH"]-0.5) > 1e-6 || math.Abs(pw["CN:511090.SH"]-0.5) > 1e-6 {
		t.Fatalf("expected 50/50 risk+bond fallback, got %+v", pw)
	}
	if !strings.Contains(pnote, "半仓") {
		t.Fatalf("unexpected partial note: %q", pnote)
	}
}

func TestETFRotationServicePaperTrackingAndPersistence(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "etf_paper.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	start := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	dayOffset := 0
	mockBars := func(sym string, extra int, bumpRisk bool) string {
		txKey := tencentChartKey(strings.TrimPrefix(sym, "CN:"))
		ret := 0.0002
		if sym == "CN:513100.SH" {
			ret = 0.004
		} else if sym == "CN:512890.SH" {
			ret = 0.003
		} else if sym == "CN:511260.SH" {
			ret = 0.001
		} else if !isETFBondSymbol(sym) {
			ret = -0.002
		}
		if bumpRisk && sym == "CN:518880.SH" {
			ret = 0.012
		}
		bars := buildSyntheticBars(start, 70+extra, 10.0, ret)
		rows := make([][]string, 0, len(bars))
		for _, b := range bars {
			px := fmt.Sprintf("%.4f", b.Close)
			rows = append(rows, []string{b.Date, px, px, px, px, "1000"})
		}
		field := "qfqday"
		if sym == "CN:513180.SH" {
			field = "day"
		}
		payload := map[string]any{
			"code": 0,
			"data": map[string]any{
				txKey: map[string]any{
					field: rows,
				},
			},
		}
		raw, _ := json.Marshal(payload)
		return string(raw)
	}

	bump := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		param := r.URL.Query().Get("param")
		txKey := strings.SplitN(param, ",", 2)[0]
		sym := ""
		for _, m := range etfUniverse {
			if tencentChartKey(m.Code) == txKey {
				sym = m.Symbol
				break
			}
		}
		_, _ = w.Write([]byte(mockBars(sym, dayOffset, bump)))
	}))
	defer srv.Close()

	svc := NewETFRotationService(st)
	svc.SetEndpoints(srv.URL, srv.URL, srv.URL)
	fixedNow := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	svc.SetClock(func() time.Time { return fixedNow })

	// 1) Initial seed
	s1 := svc.Snapshot(ctx, true)
	if s1.ReadyCount != 12 || len(s1.Strategies) != 2 {
		t.Fatalf("expected 12 ready ETFs and 2 strategies, got ready=%d strats=%d", s1.ReadyCount, len(s1.Strategies))
	}
	initNAV := s1.Strategies[0].Paper.NAV
	if math.Abs(initNAV-(1.0-etfCostPerSide)) > 1e-4 {
		t.Fatalf("expected initial entry fee deducted, got NAV=%f", initNAV)
	}
	initDate := s1.AsOfDate

	// 2) Repeat call on same trading day must NOT double-count return or history
	s1Dup := svc.Snapshot(ctx, true)
	if len(s1Dup.Strategies[0].Paper.History) != 1 || math.Abs(s1Dup.Strategies[0].Paper.NAV-initNAV) > 1e-6 {
		t.Fatalf("repeat same-day snapshot mutated paper track: %+v", s1Dup.Strategies[0].Paper)
	}

	// 3) Advance 1 trading day -> mark-to-market updated, scheduled rebalance NOT triggered yet
	dayOffset = 1
	s2 := svc.Snapshot(ctx, true)
	if s2.AsOfDate <= initDate {
		t.Fatalf("expected newer trading date, got %s <= %s", s2.AsOfDate, initDate)
	}
	if s2.Strategies[0].Paper.TradingDaysSinceRebal != 1 || s2.Strategies[0].Paper.RebalCount != 1 {
		t.Fatalf("expected 1 trading day since rebal, got %+v", s2.Strategies[0].Paper)
	}

	// 4) Advance 10 more trading days with gold surging -> scheduled rebalance triggers!
	dayOffset = 11
	bump = true
	s3 := svc.Snapshot(ctx, true)
	if s3.Strategies[0].Paper.RebalCount != 2 || s3.Strategies[0].Paper.TradingDaysSinceRebal != 0 {
		t.Fatalf("expected scheduled rebalance after >=10 trading days, got %+v", s3.Strategies[0].Paper)
	}

	// 5) Persistence across a brand-new ETFRotationService instance on the same SQLite DB
	svc2 := NewETFRotationService(st)
	svc2.SetEndpoints(srv.URL, srv.URL, srv.URL)
	sReload := svc2.Snapshot(ctx, true)
	if sReload.Strategies[0].Paper.StartedDate != initDate || sReload.Strategies[0].Paper.RebalCount != 2 {
		t.Fatalf("paper state did not persist across restart: %+v", sReload.Strategies[0].Paper)
	}

	// 6) Manual rebalance updates rebal count
	sMan, err := svc2.RebalancePaperNow(ctx, etfStrategyDualMom)
	if err != nil {
		t.Fatalf("RebalancePaperNow failed: %v", err)
	}
	if sMan.Strategies[1].Paper.RebalCount != 3 {
		t.Fatalf("expected dual mom rebal count=3 after manual sync, got %d", sMan.Strategies[1].Paper.RebalCount)
	}

	// 7) evalStrategySignal checks ETFRiskParityTrend & ETFDualMomTop2
	hit, reason, _ := evalStrategySignal("ETFRiskParityTrend", StrategyContext{
		Report:      market.ResonanceReport{Symbol: "CN:513100.SH", LatestClose: 2.2, SuggestedStopLoss: 2.0, MacroTrendUp: true},
		ETFRotation: &sMan,
	})
	if !hit || !strings.Contains(reason, "稳健分散") {
		t.Fatalf("expected ETFRiskParityTrend signal hit for 513100, got hit=%v reason=%q", hit, reason)
	}
	miss, _, wait := evalStrategySignal("ETFDualMomTop2", StrategyContext{
		Report:      market.ResonanceReport{Symbol: "CN:510300.SH", LatestClose: 3.9, SuggestedStopLoss: 3.7, MacroTrendUp: true},
		ETFRotation: &sMan,
	})
	if miss || wait == "" {
		t.Fatalf("expected ETFDualMomTop2 wait for unallocated 510300, got miss=%v wait=%q", miss, wait)
	}
}
