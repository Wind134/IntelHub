package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/quant"
	"intel-hub/internal/store"
)

func TestQuantPlatformAPIEndpointsAndFencedGates(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "quant_api.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	led := ledger.NewRepo(st)
	if err := led.Migrate(); err != nil {
		t.Fatalf("ledger migrate: %v", err)
	}
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	fixedNow := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	fg.SetClock(func() time.Time { return fixedNow })
	fg.RecordTick(market.MarketCrypto, "CRYPTO:BTCUSDT", fixedNow)
	bars := market.NewBarStore(market.DefaultRingCapacity, cal)
	_ = led.UpsertInstrument(context.Background(), market.Instrument{
		Symbol: "CRYPTO:BTCUSDT", Market: market.MarketCrypto, Code: "BTCUSDT", LotSize: 0.001, PriceStep: 0.01, Currency: "USDT",
	})
	_ = led.UpsertInstrument(context.Background(), market.Instrument{
		Symbol: "CRYPTO:ETHUSDT", Market: market.MarketCrypto, Code: "ETHUSDT", LotSize: 0.01, PriceStep: 0.01, Currency: "USDT",
	})

	const token = "test-quant-bearer-token"
	cfg := &config.Config{
		Server: config.ServerConfig{APIToken: token},
	}
	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	gw := quant.NewGateway(srv.QuantService(), led, fg, bars, cal)
	gw.SetClock(func() time.Time { return fixedNow })
	pol := gw.LoadPolicy(context.Background())
	pol.PaperAutoExecute = false
	if _, err := srv.QuantService().SavePolicy(context.Background(), pol); err != nil {
		t.Fatalf("save manual approval policy: %v", err)
	}
	srv.SetQuantGateway(gw)
	h := srv.Handler()

	// 1. Auth required
	rrUnauth := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/platform", "", nil)
	if rrUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", rrUnauth.Code)
	}

	// 2. Platform overview returns seeded accounts & valid audit chain
	rrPlat := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/platform", token, nil)
	if rrPlat.Code != http.StatusOK {
		t.Fatalf("expected 200 on /platform, got %d %s", rrPlat.Code, rrPlat.Body.String())
	}
	var snap quant.PlatformSnapshot
	if err := json.Unmarshal(rrPlat.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode platform snapshot: %v", err)
	}
	if len(snap.Accounts) < 3 || !snap.AuditValid {
		t.Fatalf("expected >=3 seeded accounts & AuditValid=true, got %+v", snap)
	}

	// 3. HA-SafeMode blocks BUY proposals with 423 Locked
	rrSafe := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/ha-safemode", token, map[string]any{
		"active": true,
		"reason": "standby failover active",
	})
	if rrSafe.Code != http.StatusOK {
		t.Fatalf("expected 200 setting HA safe mode, got %d %s", rrSafe.Code, rrSafe.Body.String())
	}
	rrBlocked := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/intents/propose", token, map[string]any{
		"intent_id":  "API-INT-SAFE",
		"account_id": "okx_paper",
		"symbol":     "CRYPTO:BTCUSDT",
		"side":       "BUY",
		"ref_price":  50000,
		"stop_loss":  49000,
	})
	if rrBlocked.Code != http.StatusLocked {
		t.Fatalf("expected 423 Locked during HA safe mode, got %d %s", rrBlocked.Code, rrBlocked.Body.String())
	}

	// Disable HA-SafeMode
	rrUnsafe := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/ha-safemode", token, map[string]any{
		"active": false,
		"reason": "",
	})
	if rrUnsafe.Code != http.StatusOK {
		t.Fatalf("expected 200 clearing HA safe mode, got %d", rrUnsafe.Code)
	}

	// 4. Propose and approve valid CRYPTO intent
	rrProp := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/intents/propose", token, map[string]any{
		"intent_id":  "API-INT-1",
		"account_id": "okx_paper",
		"symbol":     "CRYPTO:BTCUSDT",
		"side":       "BUY",
		"ref_price":  50000,
		"stop_loss":  49000,
	})
	if rrProp.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created on propose, got %d %s", rrProp.Code, rrProp.Body.String())
	}

	rrApp := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/intents/API-INT-1/approve", token, map[string]any{
		"current_price": 50050,
	})
	if rrApp.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on approve, got %d %s", rrApp.Code, rrApp.Body.String())
	}
	var approved ledger.OrderIntent
	if err := json.Unmarshal(rrApp.Body.Bytes(), &approved); err != nil {
		t.Fatalf("decode approved intent: %v", err)
	}
	if approved.Status != "FILLED" {
		t.Fatalf("expected FILLED status, got %s", approved.Status)
	}

	// 5. Propose second intent and test reject + global kill-switch
	rrProp2 := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/intents/propose", token, map[string]any{
		"intent_id":  "API-INT-2",
		"account_id": "okx_paper",
		"symbol":     "CRYPTO:ETHUSDT",
		"side":       "BUY",
		"ref_price":  3000,
		"stop_loss":  2900,
	})
	if rrProp2.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created on second propose, got %d %s", rrProp2.Code, rrProp2.Body.String())
	}
	rrRej := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/intents/API-INT-2/reject", token, map[string]any{
		"reason": "manual cancel",
	})
	if rrRej.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on reject, got %d %s", rrRej.Code, rrRej.Body.String())
	}

	// Kill switch expires any remaining pending and blocks new proposes
	rrProp3 := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/intents/propose", token, map[string]any{
		"intent_id":  "API-INT-3",
		"account_id": "okx_paper",
		"symbol":     "CRYPTO:SOLUSDT",
		"side":       "BUY",
		"ref_price":  150,
		"stop_loss":  145,
	})
	if rrProp3.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created on third propose, got %d", rrProp3.Code)
	}
	rrKill := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/kill-switch", token, map[string]any{"active": true})
	if rrKill.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on kill-switch, got %d %s", rrKill.Code, rrKill.Body.String())
	}
	it3, _ := led.GetOrderIntent(context.Background(), "API-INT-3")
	if it3 == nil || it3.Status != "EXPIRED" {
		t.Fatalf("expected API-INT-3 expired by kill-switch, got %+v", it3)
	}
	rrBlockedKill := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/intents/propose", token, map[string]any{
		"intent_id":  "API-INT-4",
		"account_id": "okx_paper",
		"symbol":     "CRYPTO:BTCUSDT",
		"side":       "BUY",
		"ref_price":  50000,
		"stop_loss":  49000,
	})
	if rrBlockedKill.Code != http.StatusLocked {
		t.Fatalf("expected 423 Locked when kill-switch active, got %d %s", rrBlockedKill.Code, rrBlockedKill.Body.String())
	}
}

func TestMarketIngestionAndFreshnessIsolation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "mkt_ingest.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	_ = led.Migrate()

	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	// 2026-04-20 02:05:00 UTC = 10:05 Asia/Shanghai (CN & HK open; US closed)
	now := time.Date(2026, 4, 20, 2, 5, 0, 0, time.UTC)
	fg.SetClock(func() time.Time { return now })
	bars := market.NewBarStore(market.DefaultRingCapacity, cal)

	const token = "mkt-ingest-token"
	srv := NewServer(&config.Config{Server: config.ServerConfig{APIToken: token}}, st, NewHub(), nil, nil, nil, nil)
	gw := quant.NewGateway(srv.QuantService(), led, fg, bars, cal)
	gw.SetClock(func() time.Time { return now })
	srv.SetQuantGateway(gw)
	h := srv.Handler()

	// Push 5x 1m bars for CN:600519 -> should become FRESH for CN while HK stays STALE
	batch := make([]market.Bar, 0, 5)
	for i := 0; i < 5; i++ {
		ts := now.Add(time.Duration(i-4) * time.Minute)
		batch = append(batch, market.Bar{
			Symbol:      "CN:600519.SH",
			Timeframe:   "1m",
			CloseTimeMS: ts.UnixMilli(),
			Open:        1500 + float64(i),
			High:        1502 + float64(i),
			Low:         1499 + float64(i),
			Close:       1501 + float64(i),
			Volume:      1200,
			Adjusted:    false,
			Source:      "edge-collector",
		})
	}
	rrIn := doJSONReq(t, h, http.MethodPost, "/api/v1/market/bars", token, map[string]any{"bars": batch})
	if rrIn.Code != http.StatusOK {
		t.Fatalf("expected 200 ingesting bars, got %d %s", rrIn.Code, rrIn.Body.String())
	}

	rrQuery := doJSONReq(t, h, http.MethodGet, "/api/v1/market/bars?symbol=CN:600519.SH&timeframe=5m&limit=10", token, nil)
	if rrQuery.Code != http.StatusOK {
		t.Fatalf("expected 200 querying 5m bars, got %d %s", rrQuery.Code, rrQuery.Body.String())
	}
	var qResp struct {
		Symbol string       `json:"symbol"`
		Bars   []market.Bar `json:"bars"`
	}
	if err := json.Unmarshal(rrQuery.Body.Bytes(), &qResp); err != nil {
		t.Fatalf("decode query bars: %v", err)
	}
	if len(qResp.Bars) == 0 {
		t.Fatalf("expected synthesized 5m bars, got none")
	}

	rrFresh := doJSONReq(t, h, http.MethodGet, "/api/v1/market/freshness", token, nil)
	if rrFresh.Code != http.StatusOK {
		t.Fatalf("expected 200 freshness, got %d", rrFresh.Code)
	}
	var fResp struct {
		Markets []market.MarketFreshness `json:"markets"`
	}
	_ = json.Unmarshal(rrFresh.Body.Bytes(), &fResp)
	byMkt := map[market.Market]string{}
	for _, m := range fResp.Markets {
		byMkt[m.Market] = m.Status
	}
	if byMkt[market.MarketCN] != "FRESH" {
		t.Fatalf("expected CN=FRESH, got %+v", byMkt)
	}
	if byMkt[market.MarketHK] != "STALE" {
		t.Fatalf("expected HK isolated as STALE while open without ticks, got %+v", byMkt)
	}

	// Phase 2 endpoints: resonance + freeze + forward outcome + leaderboard
	rrRes := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/resonance?symbol=CN:600519.SH", token, nil)
	if rrRes.Code != http.StatusOK {
		t.Fatalf("expected 200 on resonance, got %d %s", rrRes.Code, rrRes.Body.String())
	}
	rrFreeze := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/signals/freeze", token, map[string]any{
		"signal_id":         "SIG-API-1",
		"symbol":            "CN:600519.SH",
		"source_name":       "official-cninfo",
		"bull_case":         "Strong Q1 wholesale pricing",
		"invalidation_rule": "Break below 1490",
		"confidence":        80,
		"ref_price":         1505,
	})
	if rrFreeze.Code != http.StatusCreated {
		t.Fatalf("expected 201 freezing signal, got %d %s", rrFreeze.Code, rrFreeze.Body.String())
	}
	rrOut := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/signals/SIG-API-1/outcome", token, map[string]any{
		"horizon_days":         5,
		"signal_return_pct":    4.2,
		"benchmark_return_pct": 0.8,
	})
	if rrOut.Code != http.StatusOK {
		t.Fatalf("expected 200 recording outcome, got %d %s", rrOut.Code, rrOut.Body.String())
	}
	rrSigs := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/signals?horizon=5", token, nil)
	if rrSigs.Code != http.StatusOK {
		t.Fatalf("expected 200 listing signals & leaderboard, got %d %s", rrSigs.Code, rrSigs.Body.String())
	}
	var sigResp struct {
		Signals     []ledger.FrozenSignal     `json:"signals"`
		Leaderboard []ledger.SourcePerformance `json:"leaderboard"`
	}
	_ = json.Unmarshal(rrSigs.Body.Bytes(), &sigResp)
	if len(sigResp.Signals) != 1 || len(sigResp.Leaderboard) != 1 || sigResp.Leaderboard[0].WinRatePct != 100.0 {
		t.Fatalf("unexpected signals/leaderboard payload: %+v", sigResp)
	}

	// Phase 3 endpoints: zero-token EOD settlement + on-demand reconciliation
	rrEodRun := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/eod/run", token, map[string]any{
		"report_date": "2026-04-20",
		"account_id":  "futu_sim",
		"prev_equity": 9900,
		"peak_equity": 10050,
		"wins":        2,
		"losses":      1,
		"total_fees":  15.0,
	})
	if rrEodRun.Code != http.StatusOK {
		t.Fatalf("expected 200 on eod/run, got %d %s", rrEodRun.Code, rrEodRun.Body.String())
	}
	rrEodList := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/eod?account_id=futu_sim", token, nil)
	if rrEodList.Code != http.StatusOK {
		t.Fatalf("expected 200 on eod list, got %d %s", rrEodList.Code, rrEodList.Body.String())
	}
	rrRec := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/reconcile", token, map[string]any{})
	if rrRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on reconcile, got %d %s", rrRec.Code, rrRec.Body.String())
	}

	rrStratGet := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/strategies", token, nil)
	if rrStratGet.Code != http.StatusOK {
		t.Fatalf("expected 200 on strategies GET, got %d %s", rrStratGet.Code, rrStratGet.Body.String())
	}
	rrStratSet := doJSONReq(t, h, http.MethodPatch, "/api/v1/quant/strategies", token, map[string]string{
		"market":      "CN",
		"strategy_id": "MultiTFResonanceBreakout",
	})
	if rrStratSet.Code != http.StatusOK {
		t.Fatalf("expected 200 on strategies PATCH, got %d %s", rrStratSet.Code, rrStratSet.Body.String())
	}
	rrStratToggle := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/strategies/toggle", token, map[string]any{
		"market":      "CN",
		"strategy_id": "CNETFMomentumRotation",
		"enabled":     true,
	})
	if rrStratToggle.Code != http.StatusOK {
		t.Fatalf("expected 200 on strategies/toggle POST, got %d %s", rrStratToggle.Code, rrStratToggle.Body.String())
	}

	// PR 2: Dynamic connector configuration & live probe APIs
	cm := quant.NewConnectorManager(st, gw, srv.QuantService(), token)
	srv.SetQuantConnectors(cm)
	futuMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			_, _ = w.Write([]byte(`{"ok":true,"trd_env":{"dry_run":true,"trd_env":"SIMULATE","enabled":true},"quota":{"total_used":10,"max_total":300}}`))
			return
		}
		if r.URL.Path == "/trd-env" && r.Header.Get("Authorization") == "Bearer tok-123" {
			_, _ = w.Write([]byte(`{"dry_run":true,"trd_env":"SIMULATE"}`))
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer futuMock.Close()

	rrConnSave := doJSONReq(t, h, http.MethodPut, "/api/v1/quant/connectors/futu", token, map[string]any{
		"enabled":      true,
		"base_url":     futuMock.URL,
		"bearer_token": "tok-123",
	})
	if rrConnSave.Code != http.StatusOK {
		t.Fatalf("expected 200 saving futu connector, got %d %s", rrConnSave.Code, rrConnSave.Body.String())
	}
	rrConnList := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/connectors", token, nil)
	if rrConnList.Code != http.StatusOK {
		t.Fatalf("expected 200 listing connectors, got %d %s", rrConnList.Code, rrConnList.Body.String())
	}
	rrConnTest := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/connectors/futu/test", token, map[string]any{})
	if rrConnTest.Code != http.StatusOK {
		t.Fatalf("expected 200 testing futu connector, got %d %s", rrConnTest.Code, rrConnTest.Body.String())
	}

	// Crypto 4H Market State Weatherglass endpoint returns valid JSON even before service attaches
	rrWeatherEmpty := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/crypto-weather", token, nil)
	if rrWeatherEmpty.Code != http.StatusOK {
		t.Fatalf("expected 200 on crypto-weather without service, got %d %s", rrWeatherEmpty.Code, rrWeatherEmpty.Body.String())
	}
	var weatherSnap quant.CryptoWeatherSnapshot
	if err := json.Unmarshal(rrWeatherEmpty.Body.Bytes(), &weatherSnap); err != nil {
		t.Fatalf("decode crypto-weather snapshot: %v", err)
	}
	if weatherSnap.Items == nil {
		t.Fatalf("expected non-nil items array in crypto-weather response")
	}

	// Cross-asset ETF rotation endpoint returns valid JSON even before service attaches
	rrETFEmpty := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/etf-rotation", token, nil)
	if rrETFEmpty.Code != http.StatusOK {
		t.Fatalf("expected 200 on etf-rotation without service, got %d %s", rrETFEmpty.Code, rrETFEmpty.Body.String())
	}
	var etfSnap quant.ETFRotationSnapshot
	if err := json.Unmarshal(rrETFEmpty.Body.Bytes(), &etfSnap); err != nil {
		t.Fatalf("decode etf-rotation snapshot: %v", err)
	}
	if etfSnap.TotalCount != 12 || etfSnap.Strategies == nil || etfSnap.Assets == nil {
		t.Fatalf("unexpected empty etf-rotation snapshot: %+v", etfSnap)
	}
	rrETFRebal := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/etf-rotation/rebalance", token, map[string]any{})
	if rrETFRebal.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on etf-rotation/rebalance without service, got %d %s", rrETFRebal.Code, rrETFRebal.Body.String())
	}

	// Cached stale-while-revalidate: handlers must return cached snapshot immediately when !force
	cwSvc := quant.NewCryptoWeatherService(nil, nil)
	cwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"value":"45","timestamp":"1798329600"}]}`))
	}))
	defer cwSrv.Close()
	cwSvc.SetEndpoints(cwSrv.URL, cwSrv.URL, cwSrv.URL)
	_ = cwSvc.Snapshot(context.Background(), true)
	srv.SetCryptoWeatherService(cwSvc)

	etfSvc := quant.NewETFRotationService(st)
	etfSvc.SetEndpoints(cwSrv.URL, cwSrv.URL, cwSrv.URL)
	_ = etfSvc.Snapshot(context.Background(), true)
	srv.SetETFRotationService(etfSvc)

	// Shut down mock upstream to prove !force serves purely from cache without blocking.
	cwSrv.Close()

	rrCWCache := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/crypto-weather", token, nil)
	if rrCWCache.Code != http.StatusOK {
		t.Fatalf("expected cached 200 on crypto-weather, got %d", rrCWCache.Code)
	}
	rrETFCache := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/etf-rotation", token, nil)
	if rrETFCache.Code != http.StatusOK {
		t.Fatalf("expected cached 200 on etf-rotation, got %d", rrETFCache.Code)
	}
}
