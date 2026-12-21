package quant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func TestRunEODPass_MoreThan100FillsAndRecentConsecSL(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "eod_round5.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	repo := ledger.NewRepo(st)
	if err := repo.Migrate(); err != nil {
		t.Fatal(err)
	}
	cal := market.NewCalendar()
	gw := NewGateway(nil, repo, market.NewFreshnessGuard(cal), market.NewBarStore(64, cal), cal)
	now := time.Date(2026, 12, 21, 21, 30, 0, 0, time.UTC)
	ctx := context.Background()

	// Seed 120 older filled intents including a normal SELL so an ASC LIMIT 100 query would miss today's fills.
	for i := 0; i < 120; i++ {
		side := "BUY"
		if i == 50 {
			side = "SELL"
		}
		ts := now.Add(-48*time.Hour - time.Duration(1000-i)*time.Minute).Unix()
		it := ledger.OrderIntent{
			IntentID:       fmt.Sprintf("hist-%03d", i),
			AccountID:      "futu_sim",
			Symbol:         "US:AAPL.US",
			Market:         market.MarketUS,
			Side:           side,
			Qty:            1,
			RefPrice:       100,
			LimitPrice:     100,
			ExpectedTrdEnv: "SIMULATE",
			Status:         "PENDING",
			ExpiresAt:      ts + 300,
			CreatedAt:      ts,
			UpdatedAt:      ts,
		}
		if _, _, err := repo.CreateOrderIntent(ctx, it); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.UpdateOrderIntentStatus(ctx, it.IntentID, "PENDING", "APPROVED", "", 100); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.UpdateOrderIntentExecution(ctx, it.IntentID, "APPROVED", "FILLED", "", 1, 100, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := st.WriteDB().ExecContext(ctx, `UPDATE q_order_intents SET created_at=?, updated_at=? WHERE intent_id=?`, ts, ts, it.IntentID); err != nil {
			t.Fatal(err)
		}
	}

	// Add 3 newest STOP_LOSS sells (2 USD + 1 HKD) on today's trading day for multi-currency FX fee conversion.
	recent := []struct {
		id  string
		sym string
		mkt market.Market
		qty float64
		px  float64
		off time.Duration
	}{
		{"sl-1", "US:AAPL.US", market.MarketUS, 10, 200, -3 * time.Minute},
		{"sl-2", "HK:00700.HK", market.MarketHK, 100, 400, -2 * time.Minute},
		{"sl-3", "US:NVDA.US", market.MarketUS, 10, 150, -1 * time.Minute},
	}
	var expectedFeesHKD float64
	for _, r := range recent {
		ts := now.Add(r.off).Unix()
		it := ledger.OrderIntent{
			IntentID:        r.id,
			AccountID:       "futu_sim",
			Symbol:          r.sym,
			Market:          r.mkt,
			Side:            "SELL",
			Qty:             r.qty,
			RefPrice:        r.px,
			LimitPrice:      r.px,
			ExpectedTrdEnv:  "SIMULATE",
			IsEmergencyExit: true,
			Status:          "PENDING",
			ExpiresAt:       ts + 300,
			CreatedAt:       ts,
			UpdatedAt:       ts,
		}
		if _, _, err := repo.CreateOrderIntent(ctx, it); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.UpdateOrderIntentStatus(ctx, it.IntentID, "PENDING", "APPROVED", "", r.px); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.UpdateOrderIntentExecution(ctx, it.IntentID, "APPROVED", "FILLED", "", r.qty, r.px, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := st.WriteDB().ExecContext(ctx, `UPDATE q_order_intents SET created_at=?, updated_at=? WHERE intent_id=?`, ts, ts, it.IntentID); err != nil {
			t.Fatal(err)
		}
		rawFee := ledger.EstimateTradeFee(r.mkt, "SELL", r.qty*r.px)
		expectedFeesHKD += rawFee * gw.FXRate(market.DefaultCurrency(r.mkt), "HKD")
	}

	RunEODPass(ctx, gw, now, true, nil)
	reps, err := repo.ListEODReports(ctx, "futu_sim", 5)
	if err != nil || len(reps) == 0 {
		t.Fatalf("expected eod report, err=%v len=%d", err, len(reps))
	}
	rep := reps[0]
	if rep.ConsecutiveStopLosses != 3 {
		t.Fatalf("expected ConsecutiveStopLosses=3, got %d", rep.ConsecutiveStopLosses)
	}
	if rep.TotalFees < expectedFeesHKD*0.99 || rep.TotalFees > expectedFeesHKD*1.01 {
		t.Fatalf("expected FX-converted TotalFees ~%.4f HKD, got %.4f", expectedFeesHKD, rep.TotalFees)
	}
}

func TestExtractPrimarySymbol_RealNewsTitles(t *testing.T) {
	custom := append(DefaultKnownSymbols(), KnownSymbolEntry{
		Canonical: "US:TSLA.US",
		Market:    market.MarketUS,
		Code:      "TSLA.US",
		Aliases:   []string{"TESLA", "特斯拉"},
	})
	cases := []struct {
		title string
		want  string
		ok    bool
	}{
		{"NVIDIA (NVDA) 财报超预期", "US:NVDA.US", true},
		{"贵州茅台 600519 公告分红预案", "CN:600519.SH", true},
		{"腾讯控股 00700 回购 10 亿港元", "HK:00700.HK", true},
		{"$AAPL 发布新款芯片引发关注", "US:AAPL.US", true},
		{"特斯拉交付量创新高", "US:TSLA.US", true},
		{"美联储 (FED) 公布最新利率决议", "", false},
		{"AI 行业年度综述", "", false},
	}
	for _, tc := range cases {
		ev := &model.IntelEvent{RawTitle: tc.title}
		got, _, ok := ExtractPrimarySymbolWithKnown(ev, custom)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("title=%q: got (%q, %v), want (%q, %v)", tc.title, got, ok, tc.want, tc.ok)
		}
	}

	// Verify FreezeEventSignalWithOptions falls back to live price when BarStore is empty.
	st, err := store.Open(filepath.Join(t.TempDir(), "forward_round5.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	repo := ledger.NewRepo(st)
	if err := repo.Migrate(); err != nil {
		t.Fatal(err)
	}
	cal := market.NewCalendar()
	gw := NewGateway(nil, repo, market.NewFreshnessGuard(cal), market.NewBarStore(64, cal), cal)
	ev := &model.IntelEvent{
		EventCode:   "NVDA-R5-001",
		SourceName:  "sec-edgar",
		Category:    "finance",
		RawTitle:    "NVIDIA (NVDA) beats Q4 guidance",
		Score:       9,
		PublishedAt: time.Now().Unix(),
	}
	ok := FreezeEventSignalWithOptions(context.Background(), gw, ev, custom, func(_ context.Context, canon string) float64 {
		if canon == "US:NVDA.US" {
			return 142.5
		}
		return 0
	})
	if !ok {
		t.Fatalf("expected FreezeEventSignalWithOptions to succeed via price fallback")
	}
}

func TestFreqtradeBrokerAdapter_SubmitAndReconcile(t *testing.T) {
	var mu sync.Mutex
	openTrade := false
	forceEnterCalled := false
	forceExitCalled := false

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/show_config":
			_ = json.NewEncoder(w).Encode(map[string]any{"dry_run": true, "state": "running"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/forceenter":
			forceEnterCalled = true
			openTrade = true
			_ = json.NewEncoder(w).Encode(map[string]any{"trade_id": 42})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/status":
			if openTrade {
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"trade_id": 42, "pair": "SOL/USDT", "is_open": true, "amount": 2.0, "open_rate": 150.0},
				})
			} else {
				_ = json.NewEncoder(w).Encode([]any{})
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/forceexit":
			forceExitCalled = true
			openTrade = false
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "created exit order"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/trade/"):
			if openTrade {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"trade_id": 42, "pair": "SOL/USDT", "is_open": true, "amount": 2.0, "open_rate": 150.0, "fee_open_cost": 0.3,
				})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"trade_id": 42, "pair": "SOL/USDT", "is_open": false, "amount": 2.0, "open_rate": 150.0, "close_rate": 155.0, "fee_close_cost": 0.31,
				})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/balance":
			_ = json.NewEncoder(w).Encode(map[string]any{"total": 10000.0})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/stopbuy":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "stopbuy"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "ft_adapter.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	repo := ledger.NewRepo(st)
	if err := repo.Migrate(); err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	cal := market.NewCalendar()
	gw := NewGateway(svc, repo, market.NewFreshnessGuard(cal), market.NewBarStore(64, cal), cal)
	mgr := NewConnectorManager(st, gw, svc, "secret")
	if _, err := mgr.SaveAndApply(context.Background(), "freqtrade", ConnectorUpdateRequest{
		Enabled: true,
		BaseURL: ts.URL,
	}); err != nil {
		t.Fatal(err)
	}
	if !gw.HasAdapter("freqtrade") {
		t.Fatalf("expected freqtrade adapter registered on Gateway")
	}

	ad := NewFreqtradeBrokerAdapter(svc)
	dry, env, err := ad.LiveMode(context.Background())
	if err != nil || !dry || env != "PAPER" {
		t.Fatalf("unexpected LiveMode: dry=%v env=%s err=%v", dry, env, err)
	}

	bid, err := ad.SubmitLimitOrder(context.Background(), ledger.OrderIntent{
		Symbol:     "CRYPTO:SOL/USDT",
		Side:       "BUY",
		Qty:        2,
		LimitPrice: 150,
	})
	if err != nil || bid != "42" || !forceEnterCalled {
		t.Fatalf("unexpected BUY submit: bid=%s called=%v err=%v", bid, forceEnterCalled, err)
	}

	eq, pos, err := ad.FetchAccountState(context.Background())
	if err != nil || eq != 10000 || pos["CRYPTO:SOL/USDT"] != 2.0 {
		t.Fatalf("unexpected FetchAccountState: eq=%v pos=%+v err=%v", eq, pos, err)
	}

	exID, err := ad.SubmitLimitOrder(context.Background(), ledger.OrderIntent{
		Symbol:     "CRYPTO:SOL/USDT",
		Side:       "SELL",
		Qty:        2,
		LimitPrice: 155,
	})
	if err != nil || exID != "42" || !forceExitCalled {
		t.Fatalf("unexpected SELL submit: id=%s called=%v err=%v", exID, forceExitCalled, err)
	}

	status, err := ad.FetchOrderStatus(context.Background(), "42")
	if err != nil || status.Status != "FILLED" || status.AvgFillPrice != 155 {
		t.Fatalf("unexpected FetchOrderStatus: %+v err=%v", status, err)
	}
	if err := ad.CancelAllOrders(context.Background()); err != nil {
		t.Fatalf("CancelAllOrders failed: %v", err)
	}
}
