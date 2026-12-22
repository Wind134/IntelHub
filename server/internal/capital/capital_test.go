package capital

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func TestCNTwoStageVolRatioAndSignal(t *testing.T) {
	prev := make([]float64, 20)
	for i := range prev {
		prev[i] = 100.0
	}
	// 盘中开盘 60 分钟按 A 股 U 型累积曲线占比 0.375，若成交额已达 75，实时量比应为 75 / (100 * 0.375) = 2.0
	vr := ComputeVolRatio20(75.0, prev, 60)
	if math.Abs(vr-2.0) > 1e-6 {
		t.Fatalf("expected U-curve intraday vol ratio 2.0, got %.4f", vr)
	}
	// 若成交额达 112.5，量比 = 3.0 -> intraday_surge
	vrSurge := ComputeVolRatio20(112.5, prev, 60)
	if sig := ClassifyVolumeSignal(vrSurge, 0, true); sig != "intraday_surge" {
		t.Fatalf("expected intraday_surge, got %s", sig)
	}
	// 盘后定性：量比 >= 2.5 且净申购 > 0 -> confirmed_inflow；净申购 <= 0 -> high_turnover
	if sig := ClassifyVolumeSignal(2.8, 12.5, false); sig != "confirmed_inflow" {
		t.Fatalf("expected confirmed_inflow, got %s", sig)
	}
	if sig := ClassifyVolumeSignal(2.8, -1.2, false); sig != "high_turnover" {
		t.Fatalf("expected high_turnover, got %s", sig)
	}
}

func TestCNIntradaySameTimeVolRatioAndBurst(t *testing.T) {
	// 1. Real 510500 morning case: 20d avg = 47.82 yi, 09:35 turnover = 5.47 yi must NOT false-alarm.
	prevDaily := []float64{47.82e8, 47.82e8, 47.82e8, 47.82e8, 47.82e8}
	vrMorning := ComputeVolRatio20(5.47e8, prevDaily, 5)
	if vrMorning >= 1.5 {
		t.Fatalf("expected U-curve 09:35 vol ratio < 1.5, got %.2f", vrMorning)
	}
	if sig := ClassifyVolumeSignal(vrMorning, 0, true); sig != "normal" {
		t.Fatalf("expected normal signal for 09:35 normal open, got %s", sig)
	}

	// 2. Historical same-time median interpolation (resistant to a single 200e8 outlier day).
	loHist := []CNIntradayBucket{
		{BucketMin: 30, CumTurnoverRMB: 10e8},
		{BucketMin: 30, CumTurnoverRMB: 10e8},
		{BucketMin: 30, CumTurnoverRMB: 10e8},
		{BucketMin: 30, CumTurnoverRMB: 10e8},
		{BucketMin: 30, CumTurnoverRMB: 200e8}, // outlier
	}
	hiHist := []CNIntradayBucket{
		{BucketMin: 35, CumTurnoverRMB: 12e8},
		{BucketMin: 35, CumTurnoverRMB: 12e8},
		{BucketMin: 35, CumTurnoverRMB: 12e8},
		{BucketMin: 35, CumTurnoverRMB: 12e8},
		{BucketMin: 35, CumTurnoverRMB: 240e8}, // outlier
	}
	// At elapsedMin=32.5 -> 32 (frac = 0.4): expected = 10e8 + (12e8 - 10e8)*0.4 = 10.8e8
	vrHist, days, mode := ComputeSameTimeVolRatio(21.6e8, 32, prevDaily, loHist, hiHist)
	if mode != "same_time_hist" || days != 5 || math.Abs(vrHist-2.0) > 1e-6 {
		t.Fatalf("unexpected same-time hist ratio: vr=%.4f days=%d mode=%s", vrHist, days, mode)
	}

	// 3. ParseTencentM5ToBuckets skips incomplete leading day and computes lot*100*typicalPx.
	raw := []byte(`{"code":0,"data":{"sh510300":{"m5":[
		["202612181455","4.00","4.00","4.00","4.00","100000",{}],
		["202612181500","4.00","4.00","4.00","4.00","100000",{}],
		["202612210935","4.00","4.00","4.00","4.00","250000",{}],
		["202612210940","4.00","4.00","4.00","4.00","150000",{}],
		["202612211305","4.00","4.00","4.00","4.00","100000",{}]
	]}}}`)
	parsed, err := ParseTencentM5ToBuckets("510300", "sh510300", raw)
	if err != nil {
		t.Fatalf("ParseTencentM5ToBuckets failed: %v", err)
	}
	if len(parsed) != 3 {
		t.Fatalf("expected 3 buckets (incomplete 2026-12-18 skipped), got %d: %+v", len(parsed), parsed)
	}
	if parsed[0].TradeDate != "2026-12-21" || parsed[0].BucketMin != 5 || math.Abs(parsed[0].BarTurnoverRMB-1e8) > 1 {
		t.Fatalf("unexpected first bucket: %+v", parsed[0])
	}
	if parsed[2].BucketMin != 125 || math.Abs(parsed[2].CumTurnoverRMB-2e8) > 1 {
		t.Fatalf("unexpected afternoon bucket: %+v", parsed[2])
	}

	// 4. SQLite bucket persistence, history query, pruning & 5m burst alert.
	st, err := store.Open(filepath.Join(t.TempDir(), "buckets.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	repo := NewRepo(st)
	if err := repo.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	today := time.Now().In(shanghaiTZ).Format("2006-01-02")
	oldDate := time.Now().In(shanghaiTZ).AddDate(0, 0, -45).Format("2006-01-02")
	seed := make([]CNIntradayBucket, 0, 6)
	for i := 1; i <= 5; i++ {
		d := time.Now().In(shanghaiTZ).AddDate(0, 0, -i).Format("2006-01-02")
		seed = append(seed, CNIntradayBucket{Code: "510300", TradeDate: d, BucketMin: 180, CumTurnoverRMB: 40e8, BarTurnoverRMB: 1.0e8})
	}
	seed = append(seed, CNIntradayBucket{Code: "510300", TradeDate: oldDate, BucketMin: 180, CumTurnoverRMB: 40e8, BarTurnoverRMB: 1.0e8})
	if err := repo.UpsertCNIntradayBucketsBatch(ctx, seed); err != nil {
		t.Fatal(err)
	}
	if err := repo.PruneOldCNIntradayBuckets(ctx, 35); err != nil {
		t.Fatal(err)
	}
	hist, err := repo.GetCNIntradayBucketHistory(ctx, "510300", 180, today, 20)
	if err != nil || len(hist) != 5 {
		t.Fatalf("expected 5 retained buckets after prune, got %d (err=%v)", len(hist), err)
	}

	col := NewCNCollector(repo, "")
	var emitted []*model.IntelEvent
	col.onAlert = func(_ context.Context, ev *model.IntelEvent) {
		emitted = append(emitted, ev)
	}
	burstRatio, burstBase, burstDays := Compute5mBurstRatio(5.0e8, hist)
	if burstDays != 5 || math.Abs(burstRatio-5.0) > 1e-6 || math.Abs(burstBase-1.0e8) > 1 {
		t.Fatalf("unexpected burst calc: ratio=%.2f base=%.0f days=%d", burstRatio, burstBase, burstDays)
	}
	w := WatchItem{Code: "510300", Name: "沪深300ETF华泰柏瑞", Category: "沪深300", Exchange: "SH"}
	row := CNETFDaily{Code: "510300", TradeDate: today, ClosePrice: 4.03, TurnoverRMB: 55e8, VolRatio20: 1.5, VolumeSignal: "normal", IsIntraday: true}
	col.maybeEmit5mBurstAlert(ctx, w, row, CNIntradayBucket{BucketMin: 180, BarTurnoverRMB: 5.0e8}, burstRatio, burstBase, burstDays)
	col.maybeEmit5mBurstAlert(ctx, w, row, CNIntradayBucket{BucketMin: 180, BarTurnoverRMB: 5.0e8}, burstRatio, burstBase, burstDays)
	if len(emitted) != 1 || !strings.Contains(emitted[0].ZhTitle, "5分钟突发放量") {
		t.Fatalf("expected exactly 1 deduplicated 5m burst alert, got %d", len(emitted))
	}

	// Small intraday turnover (<20% of avg daily) must NOT emit cumulative intraday alert even if volRatio >= 2.5.
	emitted = nil
	smallRow := CNETFDaily{Code: "510300", TradeDate: today, ClosePrice: 4.03, TurnoverRMB: 6e8, VolRatio20: 3.0, VolumeSignal: "intraday_surge", IsIntraday: true}
	col.maybeEmitIntradayAlert(ctx, w, smallRow, 50e8, "same_time_hist", 10)
	if len(emitted) != 0 {
		t.Fatalf("expected small turnover below 20%% avg daily floor to be suppressed, got %d alerts", len(emitted))
	}
}

func TestUS13FXMLIsolationAndUnitScale(t *testing.T) {
	sample := `<?xml version="1.0" encoding="UTF-8"?>
<informationTable xmlns="http://www.sec.gov/edgar/document/thirteenf/informationtable">
  <infoTable>
    <nameOfIssuer>NVIDIA CORP</nameOfIssuer>
    <cusip>67066G104</cusip>
    <value>14000000</value>
    <shrsOrPrnAmt><sshPrnamt>100000</sshPrnamt><sshPrnamtType>SH</sshPrnamtType></shrsOrPrnAmt>
  </infoTable>
  <infoTable>
    <nameOfIssuer>NVIDIA CORP</nameOfIssuer>
    <cusip>67066G104</cusip>
    <value>5000000</value>
    <shrsOrPrnAmt><sshPrnamt>50000</sshPrnamt><sshPrnamtType>SH</sshPrnamtType></shrsOrPrnAmt>
    <putCall>Call</putCall>
  </infoTable>
</informationTable>`

	rows, err := Parse13FInfoTableXML([]byte(sample))
	if err != nil {
		t.Fatalf("parse xml: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 isolated rows (EQUITY + CALL), got %d", len(rows))
	}
	for _, r := range rows {
		if r.AssetClass == "EQUITY" && r.Shares != 100000 {
			t.Fatalf("option shares leaked into equity: %+v", r)
		}
	}

	// 测试 1拆10 拆股校准与五分类判定
	prevAdj, delta, _, estFlow, act := Classify13FAction(1000, 12000, 10.0, 130.0, true)
	if prevAdj != 10000 || delta != 2000 || act != "ADD" || estFlow != 260000 {
		t.Fatalf("unexpected split-adjusted flow: prevAdj=%v delta=%v act=%s flow=%v", prevAdj, delta, act, estFlow)
	}
}

func TestHKCohortAndTransferDetection(t *testing.T) {
	if got := ClassifyHKBrokerCohort("B01955", "富途證券國際(香港)有限公司"); got != "internet_retail" {
		t.Fatalf("expected Futu B01955 -> internet_retail, got %s", got)
	}
	if got := ClassifyHKBrokerCohort("B01590", "INTERACTIVE BROKERS HONG KONG LTD"); got != "internet_retail" {
		t.Fatalf("expected IBKR B01590 -> internet_retail, got %s", got)
	}
	if got := ClassifyHKBrokerCohort("C00019", "中國證券登記結算有限責任公司"); got != "southbound" {
		t.Fatalf("expected C00019 -> southbound, got %s", got)
	}
	if got := ClassifyHKBrokerCohort("C00001", "THE HONGKONG AND SHANGHAI BANKING CORP"); got != "foreign_inst" {
		t.Fatalf("expected HSBC -> foreign_inst, got %s", got)
	}

	// T+2 交收日回推（2026-11-30 周一 -> 前推 2 个工作日为 2026-11-26 周四）
	if td := SettlementToTradeDate("2026-11-30"); td != "2026-11-26" {
		t.Fatalf("expected T+2 trade date 2026-11-26, got %s", td)
	}

	// 跨席位转仓检测：汇丰转出 1000 万股，花旗转入 990 万股，当日市场总成交 1200 万股
	brokers := []HKBrokerPosition{
		{ParticipantID: "C00001", ParticipantName: "汇丰", Cohort: "foreign_inst", ShareDelta: -10000000},
		{ParticipantID: "C00010", ParticipantName: "花旗", Cohort: "foreign_inst", ShareDelta: 9900000},
	}
	flag, _, ids := DetectCCASSAnomalies(brokers, -100000, 12000000)
	if flag != "CUSTODIAN_TRANSFER" || !ids["C00001"] || !ids["C00010"] {
		t.Fatalf("expected CUSTODIAN_TRANSFER detection, got flag=%s ids=%v", flag, ids)
	}
}

func TestTushareHelpers(t *testing.T) {
	if got := toTSCode("159919", "SZ"); got != "159919.SZ" {
		t.Fatalf("unexpected ts code: %s", got)
	}
	if got := fromTSDate("20261127"); got != "2026-11-27" {
		t.Fatalf("unexpected date: %s", got)
	}
	rows := parseTushareTable(
		[]string{"ts_code", "trade_date", "fd_share"},
		[][]any{{"159919.SZ", "20261127", 2133201.66}},
	)
	if len(rows) != 1 || toFloat(rows[0]["fd_share"]) != 2133201.66 {
		t.Fatalf("unexpected parsed rows: %+v", rows)
	}
	// 验证真实巨额申购 (+73.9%，净值稳定) 放行，而 1拆2 折算 (份额×2，净值÷2) 被拦截
	if isLikelySplitOrCorrupt(23.34e8, 40.59e8, 2.43, 2.50) {
		t.Fatalf("real large subscription (+73.9%%) should NOT be blocked as split")
	}
	if !isLikelySplitOrCorrupt(20e8, 40e8, 4.00, 2.01) {
		t.Fatalf("2-for-1 split (shares x2, nav /2) MUST be blocked")
	}
	// 验证 A 股开盘前 5 分钟集合竞价保护、午休静默 & 美东时区自动加载
	openAuction := time.Date(2026, 11, 27, 9, 32, 0, 0, shanghaiTZ)
	if m, intra := ElapsedCNTradingMinutes(openAuction); !intra || m != 2 {
		t.Fatalf("expected 09:32 BJ elapsed=2 intraday=true, got m=%d intra=%v", m, intra)
	}
	lunch := time.Date(2026, 11, 27, 12, 0, 0, 0, shanghaiTZ)
	if _, intra := ElapsedCNTradingMinutes(lunch); intra {
		t.Fatalf("lunch break 12:00 BJ should not trigger intraday polling")
	}
	if newYorkTZ.String() != "America/New_York" {
		t.Fatalf("expected America/New_York tz, got %s", newYorkTZ.String())
	}
	// 验证国家队核心宽基过滤规则
	if !IsCoreBroadIndexETF("沪深300") || !IsCoreBroadIndexETF("科创板") {
		t.Fatalf("broad index categories should be whitelisted for alerts")
	}
	if IsCoreBroadIndexETF("医药消费") || IsCoreBroadIndexETF("大金融") {
		t.Fatalf("sector ETFs should not trigger core broad-index alerts")
	}
}

func TestClassify13FActionWithoutBaselineIsHold(t *testing.T) {
	_, delta, pct, flow, act := Classify13FAction(0, 1500, 1, 20, false)
	if act != "HOLD" || delta != 0 || pct != 0 || flow != 0 {
		t.Fatalf("first snapshot without baseline should be HOLD, got action=%s delta=%v pct=%v flow=%v", act, delta, pct, flow)
	}
	_, _, _, _, actNew := Classify13FAction(0, 1500, 1, 20, true)
	if actNew != "NEW" {
		t.Fatalf("first snapshot with baseline should be NEW, got %s", actNew)
	}
}

func TestInferCNETFExchange(t *testing.T) {
	cases := map[string]string{
		"159915": "SZ",
		"160706": "SZ",
		"510300": "SH",
		"588000": "SH",
		"000001": "SZ",
		"600519": "SH",
	}
	for code, want := range cases {
		if got := inferCNETFExchange(code); got != want {
			t.Fatalf("inferCNETFExchange(%s)=%s want %s", code, got, want)
		}
	}
}

func TestLookupTickerDoesNotBlindMatchFirstWord(t *testing.T) {
	c := &USCollector{name2Ticker: map[string]string{
		"APPLE":  "AAPL",
		"NVIDIA": "NVDA",
	}}
	if tk := c.lookupTicker("APPLE HOSPITALITY REIT"); tk != "" {
		t.Fatalf("must not map hospitality REIT to AAPL, got %q", tk)
	}
	if tk := c.lookupTicker("NVIDIA CORP"); tk != "NVDA" {
		t.Fatalf("normalized NVIDIA CORP should map to NVDA, got %q", tk)
	}
}

func TestManualSyncQueueSingleShot(t *testing.T) {
	e := &Engine{progress: make(map[string]*SyncProgress)}

	queued := e.MarkSyncQueued("cn")
	if len(queued) != 1 || queued[0] != "cn_etf" {
		t.Fatalf("first queue should start cn_etf, got %v", queued)
	}
	// 旧 HTTP 路径会在 MarkSyncQueued 后再调 TriggerSync，第二次排队必须返回空，
	// 否则会重复启动；但若因此不进入 runMarkets，就必须由 finishProgress 清掉 Running。
	if second := e.MarkSyncQueued("cn"); len(second) != 0 {
		t.Fatalf("in-flight cn_etf must not be queued twice, got %v", second)
	}
	snap := e.SnapshotProgress()
	if p, ok := snap["cn_etf"]; !ok || !p.Running {
		t.Fatal("cn_etf should stay Running after the first queue")
	}
	e.finishProgress("cn_etf", nil)
	if e.SnapshotProgress()["cn_etf"].Running {
		t.Fatal("finishProgress must clear Running so later official slots can run")
	}
	if third := e.MarkSyncQueued("cn"); len(third) != 1 || third[0] != "cn_etf" {
		t.Fatalf("after finish, official slot should queue again, got %v", third)
	}

	// 其它市场的排队不应被 cn_etf 的 Running 挡住（盘后港股/美股仍要能同步）
	e2 := &Engine{progress: make(map[string]*SyncProgress)}
	if q := e2.MarkSyncQueued("cn"); len(q) != 1 {
		t.Fatalf("cn queue: %v", q)
	}
	if q := e2.MarkSyncQueued("hk"); len(q) != 1 || q[0] != "hk_flow" {
		t.Fatalf("hk should queue independently, got %v", q)
	}
	if q := e2.MarkSyncQueued("us"); len(q) != 1 || q[0] != "us_13f" {
		t.Fatalf("us should queue independently, got %v", q)
	}
}

func TestNormalizeQuoteDateAndLookupShareBounds(t *testing.T) {
	cases := map[string]string{
		"20261130150000": "2026-11-30", // Tencent 14-digit timestamp
		"2026.12.31":     "2026-12-31", // Sina dot format
		"2026/06/30":     "2026-06-30",
		"20261127":       "2026-11-27",
		"bad":            "",
	}
	for in, want := range cases {
		if got := normalizeQuoteDate(in); got != want {
			t.Fatalf("normalizeQuoteDate(%q) = %q, want %q", in, got, want)
		}
	}

	sortedDates := []string{"2026-11-26", "2026-11-28"}
	shareMap := map[string]float64{"2026-11-26": 1000, "2026-11-28": 1200}
	if v, ok := lookupTushareShare(sortedDates, shareMap, "2026-11-27"); !ok || v != 1000 {
		t.Fatalf("2026-11-27 gap day should carry forward 1000, got %v ok=%v", v, ok)
	}
	if v, ok := lookupTushareShare(sortedDates, shareMap, "2026-11-30"); ok || v != 0 {
		t.Fatalf("2026-11-30 beyond latest TS date must NOT carry forward, got %v ok=%v", v, ok)
	}
}

func TestHKTransferCohortMathAndCJKRuneTruncation(t *testing.T) {
	// Foreign-to-foreign transfer should cancel in ForeignShares, so signed foreignTransferDelta == 0
	var snapFF HKCCASSSnapshot
	brokersFF := []HKBrokerPosition{
		{ParticipantID: "C00001", Cohort: "foreign_inst", Shares: 100, ShareDelta: -50},
		{ParticipantID: "C00010", Cohort: "foreign_inst", Shares: 250, ShareDelta: 50},
	}
	if delta := aggregateHKSnapshotCohorts(&snapFF, brokersFF, map[string]bool{"C00001": true, "C00010": true}); delta != 0 {
		t.Fatalf("expected 0 net foreignTransferDelta on foreign-to-foreign transfer, got %v", delta)
	}

	// Cross-cohort transfer (internet_retail -> foreign_inst) should isolate only foreign_inst delta (+50)
	var snapCross HKCCASSSnapshot
	brokersCross := []HKBrokerPosition{
		{ParticipantID: "B01955", Cohort: "internet_retail", Shares: 40, ShareDelta: -50},
		{ParticipantID: "C00010", Cohort: "foreign_inst", Shares: 250, ShareDelta: 50},
	}
	if delta := aggregateHKSnapshotCohorts(&snapCross, brokersCross, map[string]bool{"B01955": true, "C00010": true}); delta != 50 {
		t.Fatalf("expected +50 foreignTransferDelta on cross-cohort transfer, got %v", delta)
	}

	// Non-participant CJK name longer than 20 bytes must truncate cleanly on rune boundaries (valid UTF-8)
	html := `<table><tr><td><div class="mobile-list-body"></div></td><td><div class="mobile-list-body">香港中央結算非參與者測試超長名稱有限公司</div></td><td><div class="mobile-list-body">10,000</div></td><td><div class="mobile-list-body">1.2%</div></td></tr></table>`
	parsed := parseCCASSHTML(html, "00700", "2026-11-28")
	if len(parsed) != 1 || len([]rune(parsed[0].ParticipantID)) != 20 {
		t.Fatalf("expected 20-rune valid UTF-8 pid, got %+v", parsed)
	}
}

func TestNormalizedUS13FAliasesMatchLookup(t *testing.T) {
	m := map[string]string{}
	addDefaultUS13FAliases(m)
	c := &USCollector{name2Ticker: m}
	cases := map[string]string{
		"AMAZON COM INC":        "AMZN",
		"ALIBABA GROUP HLDG":    "BABA",
		"JD COM INC":            "JD",
		"SPDR S&P 500":           "SPY",
		"ISHARES CORE S&P 500":  "IVV",
	}
	for issuer, want := range cases {
		if got := c.lookupTicker(issuer); got != want {
			t.Fatalf("lookupTicker(%q) = %q, want %q", issuer, got, want)
		}
	}
}

func TestFetchEastmoneyUlistBatchingAndRetry(t *testing.T) {
	var calls atomic.Int32
	var batchSizes []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		// Transient 500 on first request recovers cleanly on retry
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		secids := strings.Split(r.URL.Query().Get("secids"), ",")
		batchSizes = append(batchSizes, len(secids))
		diff := make([]map[string]any, 0, len(secids))
		for _, sid := range secids {
			parts := strings.SplitN(sid, ".", 2)
			diff = append(diff, map[string]any{"f12": parts[1], "f2": 4.25})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"diff": diff}})
	}))
	defer srv.Close()

	secids := make([]string, 25)
	for i := range secids {
		secids[i] = fmt.Sprintf("1.%06d", 510000+i)
	}
	rows, err := fetchEastmoneyUlist(context.Background(), srv.Client(), srv.URL, secids, "f2,f12")
	if err != nil {
		t.Fatalf("fetchEastmoneyUlist failed: %v", err)
	}
	if len(rows) != 25 || len(batchSizes) != 3 || batchSizes[0] != 12 || batchSizes[1] != 12 || batchSizes[2] != 1 {
		t.Fatalf("expected 3 batches (12+12+1) -> 25 rows, got rows=%d batches=%v", len(rows), batchSizes)
	}
}

func TestParseTencentHKQuotesVWAP(t *testing.T) {
	// Tencent HK quote: parts[2]=code, [3]=close, [36]=vol(shares), [37]=turnover(exact HKD)
	fields := make([]string, 40)
	fields[0] = "100"
	fields[1] = "腾讯控股"
	fields[2] = "00700"
	fields[3] = "345.000"
	fields[36] = "24026461.0"
	fields[37] = "8252315394.088"
	rawLine := `v_r_hk00700="` + strings.Join(fields, "~") + `";`

	got := parseTencentHKQuotes(rawLine)
	q, ok := got["00700"]
	if !ok {
		t.Fatalf("expected 00700 parsed, got %+v", got)
	}
	wantVWAP := 8252315394.088 / 24026461.0
	if q.Close != 345.0 || q.Volume != 24026461.0 || math.Abs(q.VWAP-wantVWAP) > 1e-6 {
		t.Fatalf("unexpected parsed HK quote: %+v (wantVWAP=%.6f)", q, wantVWAP)
	}
}

func TestTushareDateBatchEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			APIName string            `json:"api_name"`
			Params  map[string]string `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.APIName {
		case "fund_share":
			if req.Params["trade_date"] != "20261201" || req.Params["ts_code"] != "" {
				t.Fatalf("unexpected fund_share batch params: %+v", req.Params)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"fields": []string{"ts_code", "trade_date", "fd_share"},
					"items":  [][]any{{"159915.SZ", "20261201", 2100.5}},
				},
			})
		case "fund_nav":
			if req.Params["nav_date"] != "20261201" || req.Params["market"] != "E" {
				t.Fatalf("unexpected fund_nav batch params: %+v", req.Params)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"fields": []string{"ts_code", "nav_date", "unit_nav"},
					"items":  [][]any{{"510300.SH", "20261201", 4.123}},
				},
			})
		}
	}))
	defer srv.Close()

	ts := &TushareClient{token: "ts-test", http: srv.Client(), endpoint: srv.URL}
	shares, err := ts.FetchFundShareByDate(context.Background(), "2026-12-01")
	if err != nil || shares["159915.SZ"] != 21005000.0 {
		t.Fatalf("unexpected shares batch: %+v err=%v", shares, err)
	}
	navs, err := ts.FetchFundNAVByDate(context.Background(), "2026-12-01")
	if err != nil || navs["510300.SH"] != 4.123 {
		t.Fatalf("unexpected navs batch: %+v err=%v", navs, err)
	}
}

func TestRepoHolderThrottleAndUS13FSkip(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "cap.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	repo := NewRepo(st)
	if err := repo.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	if err := repo.UpsertCNETFHolder(ctx, CNETFHolder{
		Code: "510300", ReportDate: "2026-06-30", ReportType: "中报机构结构", HolderName: "机构合计", HoldRatioPct: 75.5,
	}); err != nil {
		t.Fatalf("upsert holder: %v", err)
	}
	updatedMap, err := repo.GetCNETFHolderLatestUpdatedAt(ctx)
	if err != nil || updatedMap["510300"] <= 0 {
		t.Fatalf("expected non-zero updated_at for 510300, got %+v err=%v", updatedMap, err)
	}

	if err := repo.SaveUS13FFiling(ctx, US13FFiling{
		CIK: "0001067983", InstitutionName: "Berkshire", AccessionNumber: "0000950123-26-0001", ReportDate: "2026-09-30", FilingDate: "2026-11-14",
	}, nil); err != nil {
		t.Fatalf("save 13f: %v", err)
	}
	if ok, err := repo.HasUS13FFiling(ctx, padCIK("1067983"), "2026-09-30", "0000950123-26-0001"); err != nil || !ok {
		t.Fatalf("expected HasUS13FFiling true with padded CIK, got ok=%v err=%v", ok, err)
	}
	if ok, err := repo.HasUS13FFiling(ctx, "0001067983", "2026-09-30", "0000950123-26-9999"); err != nil || ok {
		t.Fatalf("amended accession must return false, got ok=%v err=%v", ok, err)
	}
}

func TestTushareQueryPagedAndBatchNAVNoPrevDayFallback(t *testing.T) {
	// 1. QueryPaged fetches second page when first page == pageSize
	var pages []string
	srvPaged := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Params map[string]string `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		pages = append(pages, req.Params["offset"])
		if req.Params["offset"] == "0" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"fields": []string{"ts_code"},
					"items":  [][]any{{"510300.SH"}, {"510500.SH"}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"fields": []string{"ts_code"},
				"items":  [][]any{{"159915.SZ"}},
			},
		})
	}))
	defer srvPaged.Close()

	tsPaged := &TushareClient{token: "ts-test", http: srvPaged.Client(), endpoint: srvPaged.URL}
	rows, err := tsPaged.QueryPaged(context.Background(), "fund_share", map[string]string{"trade_date": "20261202"}, "ts_code", 2)
	if err != nil || len(rows) != 3 || len(pages) != 2 {
		t.Fatalf("expected 3 paged rows across 2 offsets, got rows=%d pages=%v err=%v", len(rows), pages, err)
	}

	// 2. fetchBatchLatestNAV must NOT fall back to prevBusinessDay when targetDate returns empty
	var askedDates []string
	srvEmpty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Params map[string]string `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		askedDates = append(askedDates, req.Params["nav_date"])
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"fields": []string{"ts_code"}, "items": [][]any{}}})
	}))
	defer srvEmpty.Close()

	cn := &CNCollector{ts: &TushareClient{token: "ts-test", http: srvEmpty.Client(), endpoint: srvEmpty.URL}}
	navs, dt := cn.fetchBatchLatestNAV(context.Background(), "2026-12-02")
	if len(navs) != 0 || dt != "" || len(askedDates) != 1 || askedDates[0] != "20261202" {
		t.Fatalf("must query only 20261202 without prevBusinessDay fallback, got dt=%q asked=%v", dt, askedDates)
	}
}

func TestTencentFallbackBaselineAvoidsSelfVerification(t *testing.T) {
	txMap := map[string]txQuote{
		"510300": {Close: 4.0, TurnoverRMB: 1e9, MktCapYi: 100.0, QuoteDate: "2026-12-03"},
		"159919": {Close: 2.0, TurnoverRMB: 5e8, MktCapYi: 20.0, QuoteDate: "2026-12-03"},
	}
	emMap := tencentQuotesToEM(txMap)

	// SZ fallback must stay SINGLE_SOURCE without false VERIFIED from comparing txMap to itself.
	sh, bk, status, note, ok := resolveCNPrimaryShareBaseline(
		WatchItem{Code: "159919", Exchange: "SZ"},
		emMap["159919"],
		true,
		txMap,
		nil,
	)
	if !ok || sh <= 0 || bk != 0 || status != "SINGLE_SOURCE" || note != "腾讯CDN估算份额（东财降级）" {
		t.Fatalf("unexpected fallback SZ baseline: ok=%v sh=%v bk=%v status=%q note=%q", ok, sh, bk, status, note)
	}

	// SH with missing quote shares should seed cleanly from SSE official map.
	shSH, _, statusSH, _, okSH := resolveCNPrimaryShareBaseline(
		WatchItem{Code: "510310", Exchange: "SH"},
		emQuote{Close: 3.1},
		true,
		txMap,
		map[string]float64{"510310": 5e9},
	)
	if !okSH || shSH != 5e9 || statusSH != "SINGLE_SOURCE" {
		t.Fatalf("expected SSE share seeding on SH fallback, got ok=%v sh=%v status=%q", okSH, shSH, statusSH)
	}
}

func TestIsActiveIntradayRowAndTushareSettlement(t *testing.T) {
	// Only today's intraday row during active trading hours is skipped; post-close or past-day rows must settle.
	rowToday := CNETFDaily{TradeDate: "2026-12-04", IsIntraday: true}
	if !isActiveIntradayRow(rowToday, "2026-12-04", true) {
		t.Fatalf("expected today open-market intraday row to be active")
	}
	if isActiveIntradayRow(rowToday, "2026-12-04", false) {
		t.Fatalf("expected post-close same-day intraday row not to be skipped")
	}
	if isActiveIntradayRow(rowToday, "2026-12-05", false) {
		t.Fatalf("expected Friday intraday row on Saturday not to be skipped")
	}

	settled := CNETFDaily{TradeDate: "2026-12-04", IsIntraday: true}
	if !applyTushareShareRow(&settled, true, 1.23e9, nil) {
		t.Fatalf("expected applyTushareShareRow to apply SZ share")
	}
	if settled.IsIntraday || settled.TotalShares != 1.23e9 || settled.VerifyStatus != "VERIFIED" {
		t.Fatalf("expected settled non-intraday row, got %+v", settled)
	}
}

func TestCryptoParsersStoreAndHTTPEndpoints(t *testing.T) {
	// 1. Parser unit checks across OKX, Binance Vision, Hyperliquid, DeFiLlama
	okxSpotBody := []byte(`{"code":"0","data":[{"instId":"BTC-USDT","last":"45300","open24h":"44000","volCcy24h":"980000000"}]}`)
	spotMap, err := ParseOKXSpotTickers(okxSpotBody)
	if err != nil || spotMap["BTC"].Price != 45300 {
		t.Fatalf("unexpected okx spot map: %+v err=%v", spotMap, err)
	}

	okxOIBody := []byte(`{"code":"0","data":[{"instId":"BTC-USDT-SWAP","oiUsd":"1437918718.6"}]}`)
	oiMap, err := ParseOKXOpenInterest(okxOIBody)
	if err != nil || oiMap["BTC"] < 1.4e9 {
		t.Fatalf("unexpected okx oi map: %+v err=%v", oiMap, err)
	}

	r8, ann, err := ParseOKXFundingRate([]byte(`{"code":"0","data":[{"fundingRate":"0.0002"}]}`))
	if err != nil || math.Abs(r8-0.0002) > 1e-9 || math.Abs(ann-21.9) > 1e-3 {
		t.Fatalf("unexpected okx funding: r8=%v ann=%v err=%v", r8, ann, err)
	}

	ls, err := ParseOKXLongShortRatio([]byte(`{"code":"0","data":[["1797516000000","1.48"]]}`))
	if err != nil || math.Abs(ls-1.48) > 1e-6 {
		t.Fatalf("unexpected ls ratio: %v err=%v", ls, err)
	}

	buyU, sellU, netU, err := ParseOKXTakerVolume([]byte(`{"code":"0","data":[["1797516000000","40000000","65000000"]]}`))
	if err != nil || buyU != 65000000 || sellU != 40000000 || netU != 25000000 {
		t.Fatalf("unexpected taker volume: buy=%v sell=%v net=%v err=%v", buyU, sellU, netU, err)
	}

	bnMap, err := ParseBinanceVisionTickers([]byte(`[{"symbol":"BTCUSDT","lastPrice":"45310","priceChangePercent":"2.95","quoteVolume":"1519000000"}]`))
	if err != nil || bnMap["BTC"].Price != 45310 || bnMap["BTC"].Vol24hUSD != 1519000000 {
		t.Fatalf("unexpected binance vision map: %+v err=%v", bnMap, err)
	}

	hlMap, err := ParseHyperliquidMetaAndCtxs([]byte(`[{"universe":[{"name":"BTC"}]},[{"funding":"0.00001","openInterest":"40000","markPx":"45000"}]]`))
	if err != nil || math.Abs(hlMap["BTC"].OIUSD-1.8e9) > 1e-3 || math.Abs(hlMap["BTC"].FundingAnnual-8.76) > 1e-3 {
		t.Fatalf("unexpected hyperliquid map: %+v err=%v", hlMap, err)
	}

	stOv, err := ParseDeFiLlamaStablecoins([]byte(`{"peggedAssets":[{"name":"Tether","symbol":"USDT","pegType":"peggedUSD","circulating":{"peggedUSD":170000000000},"circulatingPrevDay":{"peggedUSD":169500000000},"circulatingPrevWeek":{"peggedUSD":168000000000},"circulatingPrevMonth":{"peggedUSD":165000000000}}]}`))
	if err != nil || stOv.TotalMcapUSD != 1.7e11 || stOv.Change1DUSD != 5e8 || len(stOv.TopStablecoins) != 1 {
		t.Fatalf("unexpected defillama stablecoins: %+v err=%v", stOv, err)
	}

	// 2. Store persistence + watchlist + HTTP overview/detail roundtrip
	st, err := store.Open(filepath.Join(t.TempDir(), "cap_crypto.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	repo := NewRepo(st)
	if err := repo.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ctx := context.Background()
	wl, err := repo.ListWatchlist(ctx, "crypto")
	if err != nil || len(wl) < 10 {
		t.Fatalf("expected seeded crypto watchlist >= 10 items, got %d err=%v", len(wl), err)
	}
	if err := repo.UpsertWatchItem(ctx, WatchItem{Market: "crypto", Code: "pepeusdt", Name: "PEPE"}); err != nil {
		t.Fatalf("upsert normalized crypto watch failed: %v", err)
	}
	if err := repo.DeleteWatchItem(ctx, "crypto", "pepe-usdt"); err != nil {
		t.Fatalf("delete normalized crypto watch failed: %v", err)
	}

	if err := repo.UpsertCryptoSnapshot(ctx, CryptoMarketSnapshot{
		Symbol:           "BTC",
		Name:             "Bitcoin (BTC)",
		Category:         "核心主流",
		SpotPriceUSD:     45300,
		Change24hPct:     2.95,
		SpotVol24hUSD:    980000000,
		BinancePriceUSD:  45310,
		BinanceVol24hUSD: 1519000000,
		OKXOIUSD:         1437918718,
		OKXFundingRate:   0.0002,
		OKXFundingAnnual: 21.9,
		OKXLongShort:     1.48,
		OKXTakerBuyUSD:   65000000,
		OKXTakerSellUSD:  40000000,
		OKXTakerNetUSD:   25000000,
		HLOIUSD:          1800000000,
		HLFundingAnnual:  8.76,
		TotalOIUSD:       3237918718,
		SignalTag:        "taker_inflow",
		UpdatedAt:        1797518000,
	}); err != nil {
		t.Fatalf("upsert crypto snap: %v", err)
	}
	_ = repo.InsertCryptoHistory(ctx, CryptoHistoryPoint{
		BucketTime:       "2026-12-17 22:00",
		Symbol:           "BTC",
		SpotPriceUSD:     45300,
		TotalOIUSD:       3237918718,
		OKXFundingAnnual: 21.9,
		OKXTakerNetUSD:   25000000,
	})
	rawStable, _ := json.Marshal(stOv)
	_ = repo.SaveCryptoStablecoins(ctx, string(rawStable))

	eng := NewEngine(repo, "", "")
	ws := NewWebServer(nil, st, eng)
	mux := http.NewServeMux()
	pass := func(h http.HandlerFunc) http.HandlerFunc { return h }
	ws.RegisterAPIRoutes(mux, "/api/capital", pass, pass, pass)

	rrOv := httptest.NewRecorder()
	mux.ServeHTTP(rrOv, httptest.NewRequest(http.MethodGet, "/api/capital/crypto/overview", nil))
	if rrOv.Code != http.StatusOK {
		t.Fatalf("GET crypto overview code=%d body=%s", rrOv.Code, rrOv.Body.String())
	}
	var ovPayload CryptoOverviewPayload
	if err := json.Unmarshal(rrOv.Body.Bytes(), &ovPayload); err != nil {
		t.Fatalf("decode crypto overview: %v", err)
	}
	if len(ovPayload.Items) != 1 || ovPayload.Items[0].Symbol != "BTC" || ovPayload.Stablecoins.TotalMcapUSD != 1.7e11 {
		t.Fatalf("unexpected overview payload: %+v", ovPayload)
	}

	rrDet := httptest.NewRecorder()
	mux.ServeHTTP(rrDet, httptest.NewRequest(http.MethodGet, "/api/capital/crypto/BTC", nil))
	if rrDet.Code != http.StatusOK {
		t.Fatalf("GET crypto detail code=%d body=%s", rrDet.Code, rrDet.Body.String())
	}
	var detPayload CryptoSymbolDetailPayload
	if err := json.Unmarshal(rrDet.Body.Bytes(), &detPayload); err != nil || detPayload.Item.Symbol != "BTC" || len(detPayload.History) != 1 {
		t.Fatalf("unexpected detail payload: %+v err=%v", detPayload, err)
	}

	// Verify progress finishes cleanly without staying stuck at running=true
	eng.updateProgress("crypto_flow", 97, 100, "采集 HYPE")
	if !eng.SnapshotProgress()["crypto_flow"].Running {
		t.Fatalf("expected crypto_flow progress running=true before finishProgress")
	}
	eng.finishProgress("crypto_flow", nil)
	snapProg := eng.SnapshotProgress()["crypto_flow"]
	if snapProg.Running || snapProg.Percent != 100 {
		t.Fatalf("expected crypto_flow progress cleared after finishProgress, got %+v", snapProg)
	}
}
