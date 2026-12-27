package quant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/diag"
	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

const (
	etfShortLB            = 20
	etfLongLB             = 60
	etfRebalIntervalDays  = 10
	etfCostPerSide        = 0.0003
	etfMinBars            = 61
	etfMaxWeightPerAsset  = 0.35
	etfDailyCacheTTL      = 15 * time.Minute
	etfPaperSettingKey    = "quant_etf_rotation_paper_v1"
	etfPaperInitialCap    = 100000.0
	etfPaperHistoryMaxLen = 90
	etfPaperLogMaxLen     = 20
	etfDefaultBondSym     = "CN:511260.SH"
	etfStrategyRiskParity = "etf_risk_parity_trend"
	etfStrategyDualMom    = "etf_dual_mom_top2"
)

// ETFMeta describes one instrument in the cross-asset A-share ETF rotation universe.
type ETFMeta struct {
	Symbol   string
	Code     string
	Name     string
	Category string
	IsBond   bool
}

var etfUniverse = []ETFMeta{
	{Symbol: "CN:510300.SH", Code: "510300.SH", Name: "沪深300ETF", Category: "A股宽基"},
	{Symbol: "CN:510500.SH", Code: "510500.SH", Name: "中证500ETF", Category: "A股宽基"},
	{Symbol: "CN:159915.SZ", Code: "159915.SZ", Name: "创业板ETF", Category: "A股成长"},
	{Symbol: "CN:588000.SH", Code: "588000.SH", Name: "科创50ETF", Category: "A股成长"},
	{Symbol: "CN:512890.SH", Code: "512890.SH", Name: "红利低波ETF", Category: "A股红利"},
	{Symbol: "CN:513100.SH", Code: "513100.SH", Name: "纳指100ETF", Category: "美股指数"},
	{Symbol: "CN:513500.SH", Code: "513500.SH", Name: "标普500ETF", Category: "美股指数"},
	{Symbol: "CN:513180.SH", Code: "513180.SH", Name: "恒生科技ETF", Category: "港股科技"},
	{Symbol: "CN:518880.SH", Code: "518880.SH", Name: "黄金ETF", Category: "避险商品"},
	{Symbol: "CN:511010.SH", Code: "511010.SH", Name: "5年国债ETF", Category: "国债避险", IsBond: true},
	{Symbol: "CN:511260.SH", Code: "511260.SH", Name: "10年国债ETF", Category: "国债避险", IsBond: true},
	{Symbol: "CN:511090.SH", Code: "511090.SH", Name: "30年国债ETF", Category: "国债避险", IsBond: true},
}

func etfMetaBySymbol(sym string) (ETFMeta, bool) {
	u := strings.ToUpper(strings.TrimSpace(sym))
	for _, m := range etfUniverse {
		if m.Symbol == u {
			return m, true
		}
	}
	return ETFMeta{}, false
}

// ETFUniverse returns a copy of the 12-ETF cross-asset universe.
func ETFUniverse() []ETFMeta {
	out := make([]ETFMeta, len(etfUniverse))
	copy(out, etfUniverse)
	return out
}

// ETFDailyBar represents one adjusted daily close observation for an ETF.
type ETFDailyBar struct {
	Date   string // YYYY-MM-DD
	Close  float64
	Source string
}

// ETFRotationSnapshot is the API payload exposing live target allocations, paper tracking, and asset trend stats.
type ETFRotationSnapshot struct {
	UpdatedAt  int64             `json:"updated_at"`
	AsOfDate   string            `json:"as_of_date"`
	ReadyCount int               `json:"ready_count"`
	TotalCount int               `json:"total_count"`
	Strategies []ETFStrategyPlan `json:"strategies"`
	Assets     []ETFAssetStatus  `json:"assets"`
}

// ETFStrategyPlan describes one ETF rotation strategy's current target weights and paper-tracking ledger.
type ETFStrategyPlan struct {
	ID             string              `json:"id"`
	Name           string              `json:"name"`
	Tagline        string              `json:"tagline"`
	StatusNote     string              `json:"status_note"`
	RiskTone       string              `json:"risk_tone"` // calm | mixed | defensive
	BondWeightPct  float64             `json:"bond_weight_pct"`
	Allocations    []ETFAllocationItem `json:"allocations"`
	RebalanceDiffs []ETFRebalanceDiff  `json:"rebalance_diffs"`
	Paper          ETFPaperTrack       `json:"paper"`
}

// ETFAllocationItem represents one ETF's target vs current paper weight and key trend metrics.
type ETFAllocationItem struct {
	Symbol           string  `json:"symbol"`
	Code             string  `json:"code"`
	Name             string  `json:"name"`
	Category         string  `json:"category"`
	IsBond           bool    `json:"is_bond"`
	TargetWeightPct  float64 `json:"target_weight_pct"`
	CurrentWeightPct float64 `json:"current_weight_pct"`
	Price            float64 `json:"price"`
	Ret20DPct        float64 `json:"ret_20d_pct"`
	Ret60DPct        float64 `json:"ret_60d_pct"`
	AboveMA60        bool    `json:"above_ma60"`
}

// ETFRebalanceDiff represents one actionable adjustment between current paper holdings and target weights.
type ETFRebalanceDiff struct {
	Symbol      string  `json:"symbol"`
	Name        string  `json:"name"`
	FromPct     float64 `json:"from_pct"`
	ToPct       float64 `json:"to_pct"`
	DeltaPct    float64 `json:"delta_pct"`
	ActionLabel string  `json:"action_label"`
}

// ETFPaperTrack exposes forward simulated performance for an ETF rotation strategy.
type ETFPaperTrack struct {
	InitialCapital        float64           `json:"initial_capital"`
	CurrentValue          float64           `json:"current_value"`
	NAV                   float64           `json:"nav"`
	TotalRetPct           float64           `json:"total_ret_pct"`
	MaxDDPct              float64           `json:"max_dd_pct"`
	StartedDate           string            `json:"started_date"`
	LastMarkDate          string            `json:"last_mark_date"`
	LastRebalDate         string            `json:"last_rebal_date"`
	RebalCount            int               `json:"rebal_count"`
	TradingDaysSinceRebal int               `json:"trading_days_since_rebal"`
	NextRebalInDays       int               `json:"next_rebal_in_days"`
	History               []ETFPaperPoint   `json:"history"`
	RebalanceLog          []ETFRebalanceLog `json:"rebalance_log"`
}

// ETFPaperPoint records one daily mark-to-market point in the forward paper curve.
type ETFPaperPoint struct {
	Date   string  `json:"date"`
	NAV    float64 `json:"nav"`
	RetPct float64 `json:"ret_pct"`
}

// ETFRebalanceLog records one executed simulated rebalance event.
type ETFRebalanceLog struct {
	Date        string  `json:"date"`
	Summary     string  `json:"summary"`
	TurnoverPct float64 `json:"turnover_pct"`
	FeePct      float64 `json:"fee_pct"`
}

// ETFAssetStatus exposes trend and volatility diagnostics for one ETF in the 12-ETF universe.
type ETFAssetStatus struct {
	Symbol      string  `json:"symbol"`
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Category    string  `json:"category"`
	IsBond      bool    `json:"is_bond"`
	Price       float64 `json:"price"`
	Change1DPct float64 `json:"change_1d_pct"`
	Ret20DPct   float64 `json:"ret_20d_pct"`
	Ret60DPct   float64 `json:"ret_60d_pct"`
	Vol20DPct   float64 `json:"vol_20d_pct"`
	AboveMA60   bool    `json:"above_ma60"`
	Score       float64 `json:"score"`
	LastDate    string  `json:"last_date"`
	Source      string  `json:"source"`
}

type etfPaperState struct {
	StartedDate           string             `json:"started_date"`
	LastMarkDate          string             `json:"last_mark_date"`
	LastRebalDate         string             `json:"last_rebal_date"`
	TradingDaysSinceRebal int                `json:"trading_days_since_rebal"`
	RebalCount            int                `json:"rebal_count"`
	NAV                   float64            `json:"nav"`
	PeakNAV               float64            `json:"peak_nav"`
	MaxDDPct              float64            `json:"max_dd_pct"`
	Holdings              map[string]float64 `json:"holdings"`
	LastPrices            map[string]float64 `json:"last_prices"`
	History               []ETFPaperPoint    `json:"history"`
	RebalanceLog          []ETFRebalanceLog  `json:"rebalance_log"`
}

type etfDailyCacheEntry struct {
	bars      []ETFDailyBar
	source    string
	fetchedAt time.Time
}

// ETFRotationService computes live cross-asset ETF rotation allocations and maintains
// persistent forward paper-tracking state in SQLite.
type ETFRotationService struct {
	st *store.Store

	mu           sync.RWMutex
	httpClient   *http.Client
	tencentURL   string
	yahooURL     string
	tushareURL   string
	tushareToken string
	nowFn        func() time.Time
	barCache     map[string]etfDailyCacheEntry
	lastSnap     ETFRotationSnapshot
	hasSnap      bool
	refreshing   bool
	paperMu      sync.Mutex
}

// NewETFRotationService creates an ETFRotationService backed by st for persistent paper-tracking.
func NewETFRotationService(st *store.Store) *ETFRotationService {
	return &ETFRotationService{
		st:         st,
		httpClient: &http.Client{Timeout: 8 * time.Second},
		tencentURL: defaultTencentKLineBaseURL,
		yahooURL:   defaultYahooChartBaseURL,
		tushareURL: defaultTushareBaseURL,
		nowFn:      time.Now,
		barCache:   make(map[string]etfDailyCacheEntry),
	}
}

func (s *ETFRotationService) SetEndpoints(tencentURL, yahooURL, tushareURL string) {
	s.mu.Lock()
	if v := strings.TrimRight(strings.TrimSpace(tencentURL), "/"); v != "" {
		s.tencentURL = v
	}
	if v := strings.TrimRight(strings.TrimSpace(yahooURL), "/"); v != "" {
		s.yahooURL = v
	}
	if v := strings.TrimRight(strings.TrimSpace(tushareURL), "/"); v != "" {
		s.tushareURL = v
	}
	s.mu.Unlock()
}

func (s *ETFRotationService) SetTushareToken(token string) {
	s.mu.Lock()
	s.tushareToken = strings.TrimSpace(token)
	s.mu.Unlock()
}

func (s *ETFRotationService) SetHTTPClient(c *http.Client) {
	if c == nil {
		return
	}
	s.mu.Lock()
	s.httpClient = c
	s.mu.Unlock()
}

func (s *ETFRotationService) SetClock(fn func() time.Time) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.nowFn = fn
	s.mu.Unlock()
}

func (s *ETFRotationService) now() time.Time {
	s.mu.RLock()
	fn := s.nowFn
	s.mu.RUnlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

func (s *ETFRotationService) doGET(ctx context.Context, rawURL string) ([]byte, error) {
	s.mu.RLock()
	client := s.httpClient
	s.mu.RUnlock()
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultFeederUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// ParseTencentETFQFQDaily parses Tencent fqkline qfq response, supporting both `qfqday` and
// dividend-free `day`-only responses (e.g. sh513180).
func ParseTencentETFQFQDaily(canonSym, txKey string, body []byte) ([]ETFDailyBar, error) {
	var payload struct {
		Code int                        `json:"code"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	rawSym, ok := payload.Data[txKey]
	if !ok {
		return nil, fmt.Errorf("tencent etf fqkline missing key %s", txKey)
	}
	var obj struct {
		QfqDay [][]json.RawMessage `json:"qfqday"`
		Day    [][]json.RawMessage `json:"day"`
	}
	if err := json.Unmarshal(rawSym, &obj); err != nil {
		return nil, err
	}
	rows := obj.QfqDay
	src := "tencent_qfq"
	if len(rows) == 0 {
		rows = obj.Day
		src = "tencent_day"
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("tencent etf fqkline empty for %s", canonSym)
	}
	byDate := make(map[string]ETFDailyBar, len(rows))
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		var dayStr string
		if err := json.Unmarshal(r[0], &dayStr); err != nil || len(dayStr) < 10 {
			continue
		}
		dt := normalizeETFDate(dayStr[:10])
		c := parseJSONFloat(r[2])
		if dt == "" || c <= 0 || !isFinitePos(c) {
			continue
		}
		byDate[dt] = ETFDailyBar{Date: dt, Close: c, Source: src}
	}
	return sortedETFBars(byDate), nil
}

func parseYahooETFAdjDaily(body []byte) ([]ETFDailyBar, error) {
	var payload struct {
		Chart struct {
			Result []struct {
				Timestamp  []int64 `json:"timestamp"`
				Indicators struct {
					Quote []struct {
						Close []*float64 `json:"close"`
					} `json:"quote"`
					AdjClose []struct {
						AdjClose []*float64 `json:"adjclose"`
					} `json:"adjclose"`
				} `json:"indicators"`
			} `json:"result"`
			Error *struct {
				Code        string `json:"code"`
				Description string `json:"description"`
			} `json:"error"`
		} `json:"chart"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Chart.Error != nil && payload.Chart.Error.Description != "" {
		return nil, fmt.Errorf("yahoo error: %s", payload.Chart.Error.Description)
	}
	if len(payload.Chart.Result) == 0 {
		return nil, fmt.Errorf("yahoo empty result")
	}
	res := payload.Chart.Result[0]
	var adjCloses []*float64
	if len(res.Indicators.AdjClose) > 0 {
		adjCloses = res.Indicators.AdjClose[0].AdjClose
	}
	var rawCloses []*float64
	if len(res.Indicators.Quote) > 0 {
		rawCloses = res.Indicators.Quote[0].Close
	}
	byDate := make(map[string]ETFDailyBar, len(res.Timestamp))
	for i, ts := range res.Timestamp {
		var c float64
		if i < len(adjCloses) && adjCloses[i] != nil && *adjCloses[i] > 0 {
			c = *adjCloses[i]
		} else if i < len(rawCloses) && rawCloses[i] != nil && *rawCloses[i] > 0 {
			c = *rawCloses[i]
		} else {
			continue
		}
		if !isFinitePos(c) {
			continue
		}
		dt := time.Unix(ts, 0).In(shanghaiTZ).Format("2006-01-02")
		byDate[dt] = ETFDailyBar{Date: dt, Close: c, Source: "yahoo_adj"}
	}
	bars := sortedETFBars(byDate)
	if len(bars) == 0 {
		return nil, fmt.Errorf("yahoo empty daily bars")
	}
	return bars, nil
}

func (s *ETFRotationService) fetchTushareETFDaily(ctx context.Context, tsCode string, now time.Time) ([]ETFDailyBar, error) {
	s.mu.RLock()
	tok := s.tushareToken
	base := s.tushareURL
	client := s.httpClient
	s.mu.RUnlock()
	if tok == "" {
		return nil, fmt.Errorf("tushare token unavailable")
	}
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	startDate := now.AddDate(0, 0, -160).Format("20060102")
	endDate := now.Format("20060102")

	query := func(apiName, fields string) (map[string]float64, error) {
		payload, _ := json.Marshal(map[string]any{
			"api_name": apiName,
			"token":    tok,
			"params": map[string]string{
				"ts_code":    tsCode,
				"start_date": startDate,
				"end_date":   endDate,
			},
			"fields": fields,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", defaultFeederUserAgent)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return nil, fmt.Errorf("tushare %s http %d", apiName, resp.StatusCode)
		}
		var tr struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
			Data struct {
				Fields []string `json:"fields"`
				Items  [][]any  `json:"items"`
			} `json:"data"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&tr); err != nil {
			return nil, err
		}
		if tr.Code != 0 {
			return nil, fmt.Errorf("tushare %s code=%d", apiName, tr.Code)
		}
		dateIdx, valIdx := -1, -1
		for i, f := range tr.Data.Fields {
			if f == "trade_date" {
				dateIdx = i
			} else if f == "close" || f == "adj_factor" {
				valIdx = i
			}
		}
		if dateIdx < 0 || valIdx < 0 {
			return nil, fmt.Errorf("tushare %s missing fields", apiName)
		}
		out := make(map[string]float64, len(tr.Data.Items))
		for _, row := range tr.Data.Items {
			if dateIdx >= len(row) || valIdx >= len(row) {
				continue
			}
			ds := normalizeETFDate(fmt.Sprintf("%v", row[dateIdx]))
			v := parseAnyFloat(row[valIdx])
			if ds != "" && isFinitePos(v) {
				out[ds] = v
			}
		}
		return out, nil
	}

	closes, err := query("fund_daily", "trade_date,close")
	if err != nil || len(closes) == 0 {
		return nil, fmt.Errorf("tushare fund_daily failed: %w", err)
	}
	adjs, err := query("fund_adj", "trade_date,adj_factor")
	if err != nil {
		adjs = nil
	}
	byDate := make(map[string]ETFDailyBar, len(closes))
	for dt, c := range closes {
		adj := 1.0
		if f, ok := adjs[dt]; ok && f > 0 {
			adj = f
		}
		byDate[dt] = ETFDailyBar{Date: dt, Close: c * adj, Source: "tushare_adj"}
	}
	bars := sortedETFBars(byDate)
	if len(bars) == 0 {
		return nil, fmt.Errorf("tushare empty bars for %s", tsCode)
	}
	return bars, nil
}

func (s *ETFRotationService) getDailyBars(ctx context.Context, meta ETFMeta, now time.Time, force bool) ([]ETFDailyBar, string) {
	s.mu.RLock()
	entry, hasCache := s.barCache[meta.Symbol]
	txBase := s.tencentURL
	yhBase := s.yahooURL
	hasTushare := s.tushareToken != ""
	s.mu.RUnlock()

	if !force && hasCache && len(entry.bars) > 0 && now.Sub(entry.fetchedAt) < etfDailyCacheTTL {
		return entry.bars, entry.source
	}

	// 1) Primary: Tencent qfq daily (handles both qfqday and day-only dividend-free ETFs).
	txKey := tencentChartKey(meta.Code)
	txURL := fmt.Sprintf("%s/appstock/app/fqkline/get?param=%s,day,,,100,qfq", txBase, txKey)
	if body, err := s.doGET(ctx, txURL); err == nil {
		if bars, perr := ParseTencentETFQFQDaily(meta.Symbol, txKey, body); perr == nil && len(bars) > 0 {
			src := bars[len(bars)-1].Source
			s.mu.Lock()
			s.barCache[meta.Symbol] = etfDailyCacheEntry{bars: bars, source: src, fetchedAt: now}
			s.mu.Unlock()
			return bars, src
		} else if perr != nil {
			diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "etf_rotation", Code: "ETF_TX_PARSE_FAIL", Symbol: meta.Symbol, Detail: perr.Error()})
		}
	} else {
		diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "etf_rotation", Code: "ETF_TX_FETCH_FAIL", Symbol: meta.Symbol, Detail: err.Error()})
	}

	// 2) Fallback 1: Tushare fund_daily + fund_adj (when configured).
	if hasTushare {
		if bars, err := s.fetchTushareETFDaily(ctx, meta.Code, now); err == nil && len(bars) > 0 {
			s.mu.Lock()
			s.barCache[meta.Symbol] = etfDailyCacheEntry{bars: bars, source: "tushare_adj", fetchedAt: now}
			s.mu.Unlock()
			return bars, "tushare_adj"
		} else if err != nil {
			diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "etf_rotation", Code: "ETF_TS_FETCH_FAIL", Symbol: meta.Symbol, Detail: err.Error()})
		}
	}

	// 3) Fallback 2: Yahoo Finance 6mo adjclose.
	yhTicker := ToYahooTicker(meta.Symbol)
	yhURL := fmt.Sprintf("%s/v8/finance/chart/%s?interval=1d&range=6mo", yhBase, url.QueryEscape(yhTicker))
	if body, err := s.doGET(ctx, yhURL); err == nil {
		if bars, perr := parseYahooETFAdjDaily(body); perr == nil && len(bars) > 0 {
			s.mu.Lock()
			s.barCache[meta.Symbol] = etfDailyCacheEntry{bars: bars, source: "yahoo_adj", fetchedAt: now}
			s.mu.Unlock()
			return bars, "yahoo_adj"
		} else if perr != nil {
			diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "etf_rotation", Code: "ETF_YH_PARSE_FAIL", Symbol: meta.Symbol, Detail: perr.Error()})
		}
	} else {
		diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "etf_rotation", Code: "ETF_YH_FETCH_FAIL", Symbol: meta.Symbol, Detail: err.Error()})
	}

	// Keep last-good cached bars on transient upstream errors.
	return entry.bars, entry.source
}

type etfMetrics struct {
	ready     bool
	lastDate  string
	price     float64
	chg1DPct  float64
	r20       float64
	r60       float64
	ma60      float64
	vol20     float64
	aboveMA60 bool
	score     float64
	source    string
}

func computeETFMetrics(bars []ETFDailyBar, fallbackSource string) etfMetrics {
	n := len(bars)
	if n == 0 {
		return etfMetrics{source: fallbackSource}
	}
	last := bars[n-1]
	m := etfMetrics{
		lastDate: last.Date,
		price:    last.Close,
		source:   last.Source,
	}
	if m.source == "" {
		m.source = fallbackSource
	}
	if n >= 2 && bars[n-2].Close > 0 {
		m.chg1DPct = (last.Close/bars[n-2].Close - 1.0) * 100.0
	}
	if n >= etfShortLB+1 && bars[n-1-etfShortLB].Close > 0 {
		m.r20 = last.Close/bars[n-1-etfShortLB].Close - 1.0
	}
	if n >= etfMinBars && bars[n-1-etfLongLB].Close > 0 {
		m.r60 = last.Close/bars[n-1-etfLongLB].Close - 1.0
		var sum float64
		for i := n - etfLongLB; i < n; i++ {
			sum += bars[i].Close
		}
		m.ma60 = sum / float64(etfLongLB)
		m.aboveMA60 = last.Close > m.ma60

		rets := make([]float64, 0, etfShortLB)
		for i := n - etfShortLB; i < n; i++ {
			prev := bars[i-1].Close
			if prev > 0 {
				rets = append(rets, bars[i].Close/prev-1.0)
			}
		}
		m.vol20 = sampleStdDev(rets)
		m.score = (0.5*m.r20 + 0.5*m.r60) / math.Max(m.vol20, 0.005)
		m.ready = isFinitePos(m.price) && isFinitePos(m.ma60) && math.IsNaN(m.vol20) == false
	}
	return m
}

func pickBondFallback(series map[string][]ETFDailyBar) string {
	bestSym := ""
	bestR20 := -1e9
	for _, meta := range etfUniverse {
		if !meta.IsBond {
			continue
		}
		bars := series[meta.Symbol]
		if len(bars) < etfShortLB+1 {
			continue
		}
		cNow := bars[len(bars)-1].Close
		cPrev := bars[len(bars)-1-etfShortLB].Close
		if !isFinitePos(cNow) || !isFinitePos(cPrev) {
			continue
		}
		r20 := cNow/cPrev - 1.0
		if r20 > bestR20 || (math.Abs(r20-bestR20) < 1e-12 && (bestSym == "" || meta.Symbol < bestSym)) {
			bestR20 = r20
			bestSym = meta.Symbol
		}
	}
	if bestSym == "" {
		return etfDefaultBondSym
	}
	return bestSym
}

// EvaluateETFRiskParityTrend computes inverse-volatility weights capped at 35% per trending risk ETF,
// assigning any remaining allocation to the strongest trailing-20d Treasury bond ETF.
func EvaluateETFRiskParityTrend(series map[string][]ETFDailyBar) (map[string]float64, string) {
	bondFB := pickBondFallback(series)
	invVols := make(map[string]float64)
	var totInvVol float64
	for _, meta := range etfUniverse {
		if meta.IsBond {
			continue
		}
		bars := series[meta.Symbol]
		if len(bars) < etfMinBars {
			continue
		}
		m := computeETFMetrics(bars, "")
		if !m.ready || !m.aboveMA60 || m.vol20 <= 0 {
			continue
		}
		iv := 1.0 / math.Max(m.vol20, 0.004)
		invVols[meta.Symbol] = iv
		totInvVol += iv
	}
	if len(invVols) == 0 || totInvVol <= 0 {
		return map[string]float64{bondFB: 1.0}, "当前风险资产趋势偏弱，已自动转入国债避险"
	}
	weights := make(map[string]float64, len(invVols)+1)
	var sumW float64
	for sym, iv := range invVols {
		w := math.Min(etfMaxWeightPerAsset, iv/totInvVol)
		weights[sym] = w
		sumW += w
	}
	rem := 1.0 - sumW
	if rem > 1e-6 {
		weights[bondFB] += rem
	}
	bondW := weights[bondFB]
	if bondW >= 0.45 {
		return weights, "风险资产分化，已配置部分国债平衡波动"
	}
	return weights, "多类资产趋势向好，按波动率均衡分散配置"
}

// EvaluateETFDualMomTop2 selects up to 2 trending risk ETFs using a top-3 holding buffer band,
// assigning 50% per chosen risk ETF and parking any unfilled slot into the strongest bond ETF.
func EvaluateETFDualMomTop2(series map[string][]ETFDailyBar, prevHoldings map[string]float64) (map[string]float64, string) {
	type cand struct {
		sym     string
		score   float64
		inTrend bool
	}
	bondFB := pickBondFallback(series)
	cands := make([]cand, 0, len(etfUniverse))
	for _, meta := range etfUniverse {
		if meta.IsBond {
			continue
		}
		bars := series[meta.Symbol]
		if len(bars) < etfMinBars {
			continue
		}
		m := computeETFMetrics(bars, "")
		if !m.ready {
			continue
		}
		inTrend := m.aboveMA60 && m.r20 > -0.005
		cands = append(cands, cand{sym: meta.Symbol, score: m.score, inTrend: inTrend})
	}
	sort.Slice(cands, func(i, j int) bool {
		if math.Abs(cands[i].score-cands[j].score) > 1e-12 {
			return cands[i].score > cands[j].score
		}
		return cands[i].sym < cands[j].sym
	})

	topBuf := make(map[string]bool, 3)
	for i := 0; i < len(cands) && i < 3; i++ {
		if cands[i].inTrend {
			topBuf[cands[i].sym] = true
		}
	}

	const topK = 2
	chosen := make([]string, 0, topK)
	chosenSet := make(map[string]bool, topK)
	// Retain existing risk holdings inside the top-3 buffer band (ordered by score desc).
	for _, c := range cands {
		if len(chosen) >= topK {
			break
		}
		if prevHoldings[c.sym] > 0 && topBuf[c.sym] && !chosenSet[c.sym] {
			chosen = append(chosen, c.sym)
			chosenSet[c.sym] = true
		}
	}
	for _, c := range cands {
		if len(chosen) >= topK {
			break
		}
		if c.inTrend && !chosenSet[c.sym] {
			chosen = append(chosen, c.sym)
			chosenSet[c.sym] = true
		}
	}

	weights := make(map[string]float64, 3)
	for _, sym := range chosen {
		weights[sym] = 0.5
	}
	rem := 1.0 - float64(len(chosen))*0.5
	if rem > 1e-6 {
		weights[bondFB] += rem
	}

	switch len(chosen) {
	case 2:
		return weights, "精选当前最强的 2 只趋势资产持有"
	case 1:
		return weights, "仅 1 只强势品种达标，半仓配置国债防守"
	default:
		return weights, "暂无满足趋势条件的品种，满仓国债避险"
	}
}

// CachedSnapshot returns the latest cached snapshot without blocking on network IO.
// When empty or stale beyond 15m, it triggers one background refresh.
func (s *ETFRotationService) CachedSnapshot() (ETFRotationSnapshot, bool) {
	now := s.now()
	s.mu.RLock()
	snap := s.lastSnap
	ok := s.hasSnap
	stale := !ok || snap.UpdatedAt <= 0 || now.Sub(time.Unix(snap.UpdatedAt, 0)) > etfDailyCacheTTL
	refreshing := s.refreshing
	s.mu.RUnlock()

	if stale && !refreshing {
		s.triggerAsyncRefresh()
	}
	return snap, ok
}

func (s *ETFRotationService) triggerAsyncRefresh() {
	s.mu.Lock()
	if s.refreshing {
		s.mu.Unlock()
		return
	}
	s.refreshing = true
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			s.refreshing = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.Snapshot(ctx, false)
	}()
}

// Snapshot fetches (or reuses cached) adjusted daily bars, updates persistent forward paper-tracking
// state on new trading days, and returns the full rotation snapshot.
func (s *ETFRotationService) Snapshot(ctx context.Context, forceRefresh bool) ETFRotationSnapshot {
	return s.evaluate(ctx, forceRefresh, "")
}

// RebalancePaperNow forces a fresh evaluation and immediately applies the latest target weights
// to paper tracking for strategyID (or both strategies when empty), deducting 0.03% per-side cost.
func (s *ETFRotationService) RebalancePaperNow(ctx context.Context, strategyID string) (ETFRotationSnapshot, error) {
	if s.st != nil && s.st.IsReadOnly() {
		return ETFRotationSnapshot{}, fmt.Errorf("只读备用节点暂不支持同步模拟持仓")
	}
	id := strings.TrimSpace(strategyID)
	if id != "" && id != etfStrategyRiskParity && id != etfStrategyDualMom {
		return ETFRotationSnapshot{}, fmt.Errorf("未知策略编号 %q", id)
	}
	if id == "" {
		id = "ALL"
	}
	return s.evaluate(ctx, true, id), nil
}

func (s *ETFRotationService) fetchAllSeries(ctx context.Context, now time.Time, force bool) (map[string][]ETFDailyBar, map[string]string) {
	series := make(map[string][]ETFDailyBar, len(etfUniverse))
	sources := make(map[string]string, len(etfUniverse))
	var resMu sync.Mutex
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, meta := range etfUniverse {
		wg.Add(1)
		go func(m ETFMeta) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			fctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			bars, src := s.getDailyBars(fctx, m, now, force)
			cancel()
			resMu.Lock()
			series[m.Symbol] = bars
			sources[m.Symbol] = src
			resMu.Unlock()
		}(meta)
	}
	wg.Wait()
	return series, sources
}

func (s *ETFRotationService) evaluate(ctx context.Context, forceRefresh bool, forceRebalTarget string) ETFRotationSnapshot {
	now := s.now()
	series, sources := s.fetchAllSeries(ctx, now, forceRefresh)

	latestDate := ""
	readyCount := 0
	metricsBySym := make(map[string]etfMetrics, len(etfUniverse))
	latestPrices := make(map[string]float64, len(etfUniverse))
	assets := make([]ETFAssetStatus, 0, len(etfUniverse))
	var refDates []string

	for _, meta := range etfUniverse {
		bars := series[meta.Symbol]
		m := computeETFMetrics(bars, sources[meta.Symbol])
		metricsBySym[meta.Symbol] = m
		if m.price > 0 {
			latestPrices[meta.Symbol] = m.price
		}
		if m.lastDate > latestDate {
			latestDate = m.lastDate
		}
		if m.ready {
			readyCount++
		}
		if len(bars) > len(refDates) {
			refDates = make([]string, len(bars))
			for i, b := range bars {
				refDates[i] = b.Date
			}
		}
		assets = append(assets, ETFAssetStatus{
			Symbol:      meta.Symbol,
			Code:        meta.Code,
			Name:        meta.Name,
			Category:    meta.Category,
			IsBond:      meta.IsBond,
			Price:       roundTo(m.price, 4),
			Change1DPct: roundTo(m.chg1DPct, 2),
			Ret20DPct:   roundTo(m.r20*100.0, 2),
			Ret60DPct:   roundTo(m.r60*100.0, 2),
			Vol20DPct:   roundTo(m.vol20*math.Sqrt(244.0)*100.0, 2),
			AboveMA60:   m.aboveMA60,
			Score:       roundTo(m.score, 2),
			LastDate:    m.lastDate,
			Source:      m.source,
		})
	}

	sort.Slice(assets, func(i, j int) bool {
		if assets[i].IsBond != assets[j].IsBond {
			return !assets[i].IsBond
		}
		if math.Abs(assets[i].Score-assets[j].Score) > 1e-6 {
			return assets[i].Score > assets[j].Score
		}
		return assets[i].Symbol < assets[j].Symbol
	})

	s.paperMu.Lock()
	paperStates := s.loadPaperStates(ctx)
	dirty := false

	rpWeights, rpNote := EvaluateETFRiskParityTrend(series)
	dmPrev := paperStates[etfStrategyDualMom].Holdings
	dmWeights, dmNote := EvaluateETFDualMomTop2(series, dmPrev)

	specs := []struct {
		id      string
		name    string
		tagline string
		weights map[string]float64
		note    string
	}{
		{
			id:      etfStrategyRiskParity,
			name:    "跨资产趋势风险平价",
			tagline: "按波动率均衡分散，破位自动转入国债避险",
			weights: rpWeights,
			note:    rpNote,
		},
		{
			id:      etfStrategyDualMom,
			name:    "跨资产双动量精选 Top-2",
			tagline: "优选趋势最强的 2 只资产，附前 3 名缓冲减少换手",
			weights: dmWeights,
			note:    dmNote,
		},
	}

	plans := make([]ETFStrategyPlan, 0, len(specs))
	for _, sp := range specs {
		st := paperStates[sp.id]
		changed := advancePaperState(&st, sp.weights, latestDate, latestPrices, refDates, readyCount, forceRebalTarget == "ALL" || forceRebalTarget == sp.id)
		if changed {
			paperStates[sp.id] = st
			dirty = true
		}
		plans = append(plans, buildETFStrategyPlan(sp.id, sp.name, sp.tagline, sp.note, sp.weights, st, metricsBySym))
	}

	if dirty {
		s.savePaperStates(ctx, paperStates)
	}
	s.paperMu.Unlock()

	snap := ETFRotationSnapshot{
		UpdatedAt:  now.Unix(),
		AsOfDate:   latestDate,
		ReadyCount: readyCount,
		TotalCount: len(etfUniverse),
		Strategies: plans,
		Assets:     assets,
	}

	s.mu.Lock()
	s.lastSnap = snap
	s.hasSnap = true
	s.mu.Unlock()
	return snap
}

func (s *ETFRotationService) loadPaperStates(ctx context.Context) map[string]etfPaperState {
	out := map[string]etfPaperState{
		etfStrategyRiskParity: {NAV: 1.0, PeakNAV: 1.0, Holdings: map[string]float64{}, LastPrices: map[string]float64{}},
		etfStrategyDualMom:    {NAV: 1.0, PeakNAV: 1.0, Holdings: map[string]float64{}, LastPrices: map[string]float64{}},
	}
	if s.st == nil {
		return out
	}
	raw, err := s.st.GetSetting(ctx, etfPaperSettingKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return out
	}
	var saved map[string]etfPaperState
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "etf_rotation", Code: "ETF_PAPER_LOAD_FAIL", Detail: err.Error()})
		return out
	}
	for k, v := range saved {
		if v.NAV <= 0 {
			v.NAV = 1.0
		}
		if v.PeakNAV <= 0 {
			v.PeakNAV = v.NAV
		}
		if v.Holdings == nil {
			v.Holdings = map[string]float64{}
		}
		if v.LastPrices == nil {
			v.LastPrices = map[string]float64{}
		}
		out[k] = v
	}
	return out
}

func (s *ETFRotationService) savePaperStates(ctx context.Context, states map[string]etfPaperState) {
	if s.st == nil || s.st.IsReadOnly() {
		return
	}
	raw, err := json.Marshal(states)
	if err != nil {
		return
	}
	if err := s.st.SetSetting(ctx, etfPaperSettingKey, string(raw)); err != nil {
		diag.Record(diag.Entry{Level: diag.LevelWarn, Source: diag.SourceServer, Module: "etf_rotation", Code: "ETF_PAPER_SAVE_FAIL", Detail: err.Error()})
	}
}

func advancePaperState(
	st *etfPaperState,
	target map[string]float64,
	latestDate string,
	latestPrices map[string]float64,
	refDates []string,
	readyCount int,
	forceRebal bool,
) bool {
	if latestDate == "" || readyCount < 6 || len(target) == 0 {
		return false
	}
	changed := false

	// 1) Initial seed
	if st.StartedDate == "" {
		var sumW float64
		for _, w := range target {
			sumW += w
		}
		fee := sumW * etfCostPerSide
		st.NAV = 1.0 * (1.0 - fee)
		st.PeakNAV = st.NAV
		st.MaxDDPct = 0
		st.StartedDate = latestDate
		st.LastMarkDate = latestDate
		st.LastRebalDate = latestDate
		st.TradingDaysSinceRebal = 0
		st.RebalCount = 1
		st.Holdings = cloneWeights(target)
		st.LastPrices = cloneWeights(latestPrices)
		st.History = []ETFPaperPoint{{
			Date:   latestDate,
			NAV:    roundTo(st.NAV, 5),
			RetPct: roundTo((st.NAV-1.0)*100.0, 2),
		}}
		st.RebalanceLog = []ETFRebalanceLog{{
			Date:        latestDate,
			Summary:     "初始化模拟配置：" + summarizeWeightsPlain(target),
			TurnoverPct: roundTo(sumW*100.0, 1),
			FeePct:      roundTo(fee*100.0, 3),
		}}
		return true
	}

	// 2) Mark-to-market when a newer trading day arrives
	if latestDate > st.LastMarkDate {
		elapsed := countNewDates(refDates, st.LastMarkDate, latestDate)
		var portRet float64
		for sym, w := range st.Holdings {
			if w <= 0 {
				continue
			}
			prev := st.LastPrices[sym]
			curr := latestPrices[sym]
			if isFinitePos(prev) && isFinitePos(curr) {
				portRet += w * (curr/prev - 1.0)
			}
		}
		st.NAV = math.Max(0.01, st.NAV*(1.0+portRet))
		if st.NAV > st.PeakNAV {
			st.PeakNAV = st.NAV
		}
		dd := (st.PeakNAV - st.NAV) / math.Max(st.PeakNAV, 1e-12) * 100.0
		if dd > st.MaxDDPct {
			st.MaxDDPct = dd
		}
		st.LastMarkDate = latestDate
		st.LastPrices = cloneWeights(latestPrices)
		st.TradingDaysSinceRebal += elapsed
		st.History = append(st.History, ETFPaperPoint{
			Date:   latestDate,
			NAV:    roundTo(st.NAV, 5),
			RetPct: roundTo((st.NAV-1.0)*100.0, 2),
		})
		if len(st.History) > etfPaperHistoryMaxLen {
			st.History = st.History[len(st.History)-etfPaperHistoryMaxLen:]
		}
		changed = true

		// 3) Scheduled rebalance every 10 trading days
		if st.TradingDaysSinceRebal >= etfRebalIntervalDays {
			applyPaperRebalance(st, target, latestDate, "例行调仓：")
			changed = true
		}
	}

	// 4) Manual sync rebalance
	if forceRebal {
		applyPaperRebalance(st, target, latestDate, "手动同步最新配置：")
		changed = true
	}

	return changed
}

func applyPaperRebalance(st *etfPaperState, target map[string]float64, date, prefix string) {
	allSyms := make(map[string]bool, len(st.Holdings)+len(target))
	for s := range st.Holdings {
		allSyms[s] = true
	}
	for s := range target {
		allSyms[s] = true
	}
	var grossDelta float64
	for s := range allSyms {
		grossDelta += math.Abs(target[s] - st.Holdings[s])
	}
	oneWayTurn := 0.5 * grossDelta
	fee := grossDelta * etfCostPerSide
	if fee > 0 {
		st.NAV = math.Max(0.01, st.NAV*(1.0-fee))
		if len(st.History) > 0 && st.History[len(st.History)-1].Date == date {
			st.History[len(st.History)-1].NAV = roundTo(st.NAV, 5)
			st.History[len(st.History)-1].RetPct = roundTo((st.NAV-1.0)*100.0, 2)
		}
		dd := (st.PeakNAV - st.NAV) / math.Max(st.PeakNAV, 1e-12) * 100.0
		if dd > st.MaxDDPct {
			st.MaxDDPct = dd
		}
	}
	st.Holdings = cloneWeights(target)
	st.LastRebalDate = date
	st.TradingDaysSinceRebal = 0
	st.RebalCount++
	entry := ETFRebalanceLog{
		Date:        date,
		Summary:     prefix + summarizeWeightsPlain(target),
		TurnoverPct: roundTo(oneWayTurn*100.0, 1),
		FeePct:      roundTo(fee*100.0, 3),
	}
	st.RebalanceLog = append([]ETFRebalanceLog{entry}, st.RebalanceLog...)
	if len(st.RebalanceLog) > etfPaperLogMaxLen {
		st.RebalanceLog = st.RebalanceLog[:etfPaperLogMaxLen]
	}
}

func buildETFStrategyPlan(
	id, name, tagline, statusNote string,
	target map[string]float64,
	st etfPaperState,
	metrics map[string]etfMetrics,
) ETFStrategyPlan {
	var bondWeight float64
	allocs := make([]ETFAllocationItem, 0, len(target))
	for sym, w := range target {
		if w <= 1e-5 {
			continue
		}
		meta, ok := etfMetaBySymbol(sym)
		if !ok {
			meta = ETFMeta{Symbol: sym, Code: strings.TrimPrefix(sym, "CN:"), Name: sym}
		}
		if meta.IsBond {
			bondWeight += w
		}
		m := metrics[sym]
		allocs = append(allocs, ETFAllocationItem{
			Symbol:           meta.Symbol,
			Code:             meta.Code,
			Name:             meta.Name,
			Category:         meta.Category,
			IsBond:           meta.IsBond,
			TargetWeightPct:  roundTo(w*100.0, 1),
			CurrentWeightPct: roundTo(st.Holdings[sym]*100.0, 1),
			Price:            roundTo(m.price, 4),
			Ret20DPct:        roundTo(m.r20*100.0, 2),
			Ret60DPct:        roundTo(m.r60*100.0, 2),
			AboveMA60:        m.aboveMA60,
		})
	}
	sort.Slice(allocs, func(i, j int) bool {
		if math.Abs(allocs[i].TargetWeightPct-allocs[j].TargetWeightPct) > 0.01 {
			return allocs[i].TargetWeightPct > allocs[j].TargetWeightPct
		}
		return allocs[i].Symbol < allocs[j].Symbol
	})

	diffs := make([]ETFRebalanceDiff, 0)
	if st.StartedDate != "" {
		allSyms := make(map[string]bool, len(target)+len(st.Holdings))
		for s := range target {
			allSyms[s] = true
		}
		for s := range st.Holdings {
			allSyms[s] = true
		}
		for s := range allSyms {
			fromPct := st.Holdings[s] * 100.0
			toPct := target[s] * 100.0
			delta := toPct - fromPct
			if math.Abs(delta) < 0.5 {
				continue
			}
			label := "增配"
			switch {
			case fromPct < 0.1 && toPct >= 0.5:
				label = "新买入"
			case toPct < 0.1 && fromPct >= 0.5:
				label = "清仓"
			case delta < 0:
				label = "减配"
			}
			meta, ok := etfMetaBySymbol(s)
			dispName := s
			if ok {
				dispName = meta.Name
			}
			diffs = append(diffs, ETFRebalanceDiff{
				Symbol:      s,
				Name:        dispName,
				FromPct:     roundTo(fromPct, 1),
				ToPct:       roundTo(toPct, 1),
				DeltaPct:    roundTo(delta, 1),
				ActionLabel: label,
			})
		}
		sort.Slice(diffs, func(i, j int) bool {
			if math.Abs(math.Abs(diffs[i].DeltaPct)-math.Abs(diffs[j].DeltaPct)) > 0.01 {
				return math.Abs(diffs[i].DeltaPct) > math.Abs(diffs[j].DeltaPct)
			}
			return diffs[i].Symbol < diffs[j].Symbol
		})
	}

	riskTone := "calm"
	if bondWeight >= 0.99 {
		riskTone = "defensive"
	} else if bondWeight >= 0.45 {
		riskTone = "mixed"
	}

	nextIn := etfRebalIntervalDays - st.TradingDaysSinceRebal
	if nextIn < 0 {
		nextIn = 0
	}
	nav := st.NAV
	if nav <= 0 {
		nav = 1.0
	}
	hist := st.History
	if hist == nil {
		hist = []ETFPaperPoint{}
	}
	logs := st.RebalanceLog
	if logs == nil {
		logs = []ETFRebalanceLog{}
	}

	return ETFStrategyPlan{
		ID:             id,
		Name:           name,
		Tagline:        tagline,
		StatusNote:     statusNote,
		RiskTone:       riskTone,
		BondWeightPct:  roundTo(bondWeight*100.0, 1),
		Allocations:    allocs,
		RebalanceDiffs: diffs,
		Paper: ETFPaperTrack{
			InitialCapital:        etfPaperInitialCap,
			CurrentValue:          roundTo(etfPaperInitialCap*nav, 2),
			NAV:                   roundTo(nav, 5),
			TotalRetPct:           roundTo((nav-1.0)*100.0, 2),
			MaxDDPct:              roundTo(st.MaxDDPct, 2),
			StartedDate:           st.StartedDate,
			LastMarkDate:          st.LastMarkDate,
			LastRebalDate:         st.LastRebalDate,
			RebalCount:            st.RebalCount,
			TradingDaysSinceRebal: st.TradingDaysSinceRebal,
			NextRebalInDays:       nextIn,
			History:               hist,
			RebalanceLog:          logs,
		},
	}
}

func summarizeWeightsPlain(weights map[string]float64) string {
	type kv struct {
		name string
		pct  float64
	}
	list := make([]kv, 0, len(weights))
	for sym, w := range weights {
		if w <= 0.005 {
			continue
		}
		nm := sym
		if m, ok := etfMetaBySymbol(sym); ok {
			nm = m.Name
		}
		list = append(list, kv{name: nm, pct: w * 100.0})
	}
	sort.Slice(list, func(i, j int) bool {
		if math.Abs(list[i].pct-list[j].pct) > 0.01 {
			return list[i].pct > list[j].pct
		}
		return list[i].name < list[j].name
	})
	parts := make([]string, 0, len(list))
	for _, it := range list {
		parts = append(parts, fmt.Sprintf("%s %.0f%%", it.name, it.pct))
	}
	return strings.Join(parts, " + ")
}

func countNewDates(refDates []string, lastMarkDate, latestDate string) int {
	count := 0
	for _, d := range refDates {
		if d > lastMarkDate && d <= latestDate {
			count++
		}
	}
	if count <= 0 {
		return 1
	}
	return count
}

func normalizeETFDate(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) == 8 && !strings.Contains(s, "-") {
		return s[0:4] + "-" + s[4:6] + "-" + s[6:8]
	}
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	return ""
}

func sortedETFBars(byDate map[string]ETFDailyBar) []ETFDailyBar {
	out := make([]ETFDailyBar, 0, len(byDate))
	for _, b := range byDate {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

func sampleStdDev(xs []float64) float64 {
	n := len(xs)
	if n < 2 {
		return 0
	}
	var sum float64
	for _, x := range xs {
		sum += x
	}
	mean := sum / float64(n)
	var sq float64
	for _, x := range xs {
		d := x - mean
		sq += d * d
	}
	return math.Sqrt(sq / float64(n-1))
}

func parseAnyFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		raw, _ := json.Marshal(x)
		return parseJSONFloat(raw)
	default:
		return 0
	}
}

func isFinitePos(v float64) bool {
	return v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func roundTo(v float64, decimals int) float64 {
	pow := math.Pow(10, float64(decimals))
	return math.Round(v*pow) / pow
}

func cloneWeights(src map[string]float64) map[string]float64 {
	dst := make(map[string]float64, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// isETFBondSymbol reports whether canonSym is one of the 3 Treasury bond ETFs in the rotation universe.
func isETFBondSymbol(canonSym string) bool {
	m, ok := etfMetaBySymbol(canonSym)
	return ok && m.IsBond
}

// _ ensures market package import remains referenced for canonical CN normalization helpers.
var _ = market.MarketCN
