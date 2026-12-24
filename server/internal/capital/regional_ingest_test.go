package capital

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func TestParse13FInfoTableXMLCharsets(t *testing.T) {
	usASCII := `<?xml version="1.0" encoding="us-ascii"?>
<informationTable xmlns="http://www.sec.gov/edgar/document/thirteenf/informationtable">
  <infoTable>
    <nameOfIssuer>APPLE INC</nameOfIssuer>
    <cusip>037833100</cusip>
    <value>1000000</value>
    <shrsOrPrnAmt><sshPrnamt>5000</sshPrnamt><sshPrnamtType>SH</sshPrnamtType></shrsOrPrnAmt>
  </infoTable>
</informationTable>`
	rows, err := Parse13FInfoTableXML([]byte(usASCII))
	if err != nil {
		t.Fatalf("us-ascii parse failed: %v", err)
	}
	if len(rows) != 1 || rows[0].CUSIP != "037833100" || rows[0].Shares != 5000 {
		t.Fatalf("unexpected rows: %+v", rows)
	}

	latin1 := append([]byte(`<?xml version="1.0" encoding="iso-8859-1"?><informationTable><infoTable><nameOfIssuer>CAF`), 0xC9)
	latin1 = append(latin1, []byte(` SA</nameOfIssuer><cusip>123456789</cusip><value>500</value><shrsOrPrnAmt><sshPrnamt>100</sshPrnamt><sshPrnamtType>SH</sshPrnamtType></shrsOrPrnAmt></infoTable></informationTable>`)...)
	rows, err = Parse13FInfoTableXML(latin1)
	if err != nil {
		t.Fatalf("iso-8859-1 parse failed: %v", err)
	}
	if len(rows) != 1 || rows[0].Issuer != "CAFÉ SA" {
		t.Fatalf("unexpected latin1 rows: %+v", rows)
	}
}

func TestIngestCNPayloadGuardsAndAlerts(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cap_edge.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	repo := NewRepo(st)
	if err := repo.Migrate(); err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(repo, "", "")
	eng.SetRegion("us")

	var mu sync.Mutex
	var alerts []*model.IntelEvent
	eng.SetAlertSink(func(ctx context.Context, ev *model.IntelEvent) {
		mu.Lock()
		alerts = append(alerts, ev)
		mu.Unlock()
	})

	ctx := context.Background()
	todayBJ := time.Now().In(shanghaiTZ).Format("2006-01-02")

	// Seed settled historical day + 5 prior bucket days for 5m burst baseline.
	var histDaily []CNETFDaily
	var histBuckets []CNIntradayBucket
	for i := 1; i <= 6; i++ {
		d := time.Now().In(shanghaiTZ).AddDate(0, 0, -i).Format("2006-01-02")
		histDaily = append(histDaily, CNETFDaily{
			Code: "510300", TradeDate: d, TotalShares: 1e10, NAV: 4.0, ClosePrice: 4.0,
			TurnoverRMB: 20e8, IsIntraday: false, VerifyStatus: "VERIFIED",
		})
		histBuckets = append(histBuckets, CNIntradayBucket{
			Code: "510300", TradeDate: d, BucketMin: 60, CumTurnoverRMB: 6e8, BarTurnoverRMB: 1e8,
		})
	}
	if err := repo.UpsertCNETFDailyBatch(ctx, histDaily); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertCNIntradayBucketsBatch(ctx, histBuckets); err != nil {
		t.Fatal(err)
	}

	// Settled row for today must NOT be overwritten by an intraday push.
	settledToday := CNETFDaily{
		Code: "510300", TradeDate: todayBJ, TotalShares: 1.02e10, ShareDelta: 2e8,
		NAV: 4.05, ClosePrice: 4.05, TurnoverRMB: 30e8, NetFlowRMB: 8.1,
		IsIntraday: false, VerifyStatus: "VERIFIED", SourceNote: "Tushare Pro fund_share 官方历史份额",
	}
	if err := repo.UpsertCNETFDailyBatch(ctx, []CNETFDaily{settledToday}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := eng.IngestCNPayload(ctx, CNIngestPayload{
		SourceRegion: "cn",
		Mode:         "intraday",
		DailyRows: []CNETFDaily{{
			Code: "510300", TradeDate: todayBJ, TotalShares: 9e9, ClosePrice: 3.9,
			TurnoverRMB: 1e8, IsIntraday: false, SourceNote: "should-be-ignored",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	series, _ := repo.GetCNETFSeries(ctx, "510300", 10)
	last := series[len(series)-1]
	if last.IsIntraday || last.TotalShares != 1.02e10 {
		t.Fatalf("settled row was overwritten by intraday push: %+v", last)
	}
	if !eng.IsCNEdgeIntradayFresh(time.Now()) {
		t.Fatalf("expected intraday freshness to be active")
	}

	// Intraday push on a separate core broad ETF (510050) should trigger surge + 5m burst alerts.
	for i := 1; i <= 6; i++ {
		d := time.Now().In(shanghaiTZ).AddDate(0, 0, -i).Format("2006-01-02")
		_ = repo.UpsertCNETFDailyBatch(ctx, []CNETFDaily{{
			Code: "510050", TradeDate: d, TotalShares: 5e9, NAV: 2.5, ClosePrice: 2.5, TurnoverRMB: 20e8,
		}})
		_ = repo.UpsertCNIntradayBucketsBatch(ctx, []CNIntradayBucket{{
			Code: "510050", TradeDate: d, BucketMin: 60, CumTurnoverRMB: 5e8, BarTurnoverRMB: 1e8,
		}})
	}
	if _, _, _, err := eng.IngestCNPayload(ctx, CNIngestPayload{
		SourceRegion: "cn",
		Mode:         "intraday",
		DailyRows: []CNETFDaily{{
			Code: "510050", TradeDate: todayBJ, TotalShares: 5e9, ClosePrice: 2.6,
			TurnoverRMB: 12e8, VolRatio20: 3.2, VolumeSignal: "intraday_surge",
			IsIntraday: true, SourceNote: "盘中历史同期量比（对比近6日同时段中位数）",
		}},
		Buckets: []CNIntradayBucket{{
			Code: "510050", TradeDate: todayBJ, BucketMin: 60, CumTurnoverRMB: 12e8, BarTurnoverRMB: 5e8,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotAlerts := len(alerts)
	mu.Unlock()
	if gotAlerts != 2 {
		t.Fatalf("expected 2 alerts (intraday surge + 5m burst), got %d", gotAlerts)
	}

	// EOD push persists holders, updates status, and marks EOD freshness.
	_, _, accHolders, err := eng.IngestCNPayload(ctx, CNIngestPayload{
		SourceRegion: "cn",
		Mode:         "eod",
		DataAsOf:     "2026-12-21",
		SourceLabel:  "CN Edge · Test",
		ItemCount:    26,
		FinalBatch:   true,
		Holders: []CNETFHolder{{
			Code: "510300", ReportDate: "2026-06-30", ReportType: "中报机构结构",
			HolderName: "机构投资者合计", SharesHeld: 1e9, HoldRatioPct: 50,
		}},
	})
	if err != nil || accHolders != 1 {
		t.Fatalf("eod ingest failed: err=%v holders=%d", err, accHolders)
	}
	if !eng.IsCNEdgeEODFresh(time.Now()) {
		t.Fatalf("expected EOD freshness to be active")
	}
	if eng.IsCNEdgeEODFresh(time.Now().Add(CNEdgeEODFreshWindow + time.Minute)) {
		t.Fatalf("expected EOD freshness to expire after window")
	}
	statuses, _ := repo.ListSyncStatuses(ctx)
	found := false
	for _, s := range statuses {
		if s.Market == "cn_etf" && s.DataAsOf == "2026-12-21" && strings.Contains(s.SourceLabel, "CN Edge") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected cn_etf sync status to reflect edge push, got %+v", statuses)
	}
}

func TestIsCNEODScheduleWindowStagger(t *testing.T) {
	mk := func(day string, hh, mm int) time.Time {
		t, err := time.ParseInLocation("2006-01-02 15:04", day+" "+pad2(hh)+":"+pad2(mm), shanghaiTZ)
		if err != nil {
			panic(err)
		}
		return t
	}
	// 2026-12-24 is Thursday
	cases := []struct {
		name string
		at   time.Time
		isCN bool
		want bool
	}{
		{"cn morning 08:45", mk("2026-12-24", 8, 45), true, true},
		{"us morning 08:45", mk("2026-12-24", 8, 45), false, false},
		{"us morning 08:50", mk("2026-12-24", 8, 50), false, true},
		{"cn evening 19:30", mk("2026-12-24", 19, 30), true, true},
		{"us evening 19:30", mk("2026-12-24", 19, 30), false, false},
		{"us evening 19:35", mk("2026-12-24", 19, 35), false, true},
		{"cn evening 21:30", mk("2026-12-24", 21, 30), true, true},
		{"us evening 21:30", mk("2026-12-24", 21, 30), false, false},
		{"us evening 21:35", mk("2026-12-24", 21, 35), false, true},
		{"cn evening 22:35", mk("2026-12-24", 22, 35), true, false},
		{"us evening 22:35", mk("2026-12-24", 22, 35), false, true},
		{"sat morning 08:50", mk("2026-12-26", 8, 50), false, true},
		{"sun morning 08:50", mk("2026-12-27", 8, 50), false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isCNEODScheduleWindow(tc.at, tc.isCN); got != tc.want {
				t.Fatalf("isCNEODScheduleWindow(%s, isCN=%v) = %v, want %v", tc.at, tc.isCN, got, tc.want)
			}
		})
	}
}

func pad2(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}
