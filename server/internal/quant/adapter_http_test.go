package quant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

func TestHTTPBrokerAdapterAndBarIngestion(t *testing.T) {
	var cancelled bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-sidecar" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/trd-env":
			_ = json.NewEncoder(w).Encode(map[string]any{"dry_run": true, "trd_env": "SIMULATE"})
		case "/orders/limit":
			_ = json.NewEncoder(w).Encode(map[string]any{"broker_order_id": "FUTU-8801"})
		case "/orders/cancel-all":
			cancelled = true
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case "/account/state":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"equity":    10250.5,
				"positions": map[string]float64{"HK:00700.HK": 100},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	ad := NewHTTPBrokerAdapter("futu", ts.URL, "secret-sidecar")
	dry, env, err := ad.LiveMode(context.Background())
	if err != nil || !dry || env != "SIMULATE" {
		t.Fatalf("unexpected LiveMode result: dry=%v env=%s err=%v", dry, env, err)
	}
	oid, err := ad.SubmitLimitOrder(context.Background(), ledger.OrderIntent{
		IntentID: "INT-HTTP-1",
		Symbol:   "HK:00700.HK",
		Side:     "BUY",
		Qty:      100,
	})
	if err != nil || oid != "FUTU-8801" {
		t.Fatalf("unexpected SubmitLimitOrder result: oid=%s err=%v", oid, err)
	}
	eq, pos, err := ad.FetchAccountState(context.Background())
	if err != nil || eq != 10250.5 || pos["HK:00700.HK"] != 100 {
		t.Fatalf("unexpected FetchAccountState result: eq=%.2f pos=%+v err=%v", eq, pos, err)
	}
	if err := ad.CancelAllOrders(context.Background()); err != nil || !cancelled {
		t.Fatalf("expected CancelAllOrders ok, cancelled=%v err=%v", cancelled, err)
	}

	// Test Gateway.IngestBars rejects adjusted bars and records per-market freshness.
	st, err := store.Open(filepath.Join(t.TempDir(), "ingest.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	_ = led.Migrate()
	cal := market.NewCalendar()
	fg := market.NewFreshnessGuard(cal)
	fixedNow := time.Date(2026, 4, 20, 2, 0, 0, 0, time.UTC) // 10:00 Asia/Shanghai
	fg.SetClock(func() time.Time { return fixedNow })
	gw := NewGateway(NewService(st, nil), led, fg, market.NewBarStore(market.DefaultRingCapacity, cal), cal)
	gw.SetClock(func() time.Time { return fixedNow })

	if _, err := gw.IngestBars([]market.Bar{{
		Symbol:      "CN:600519",
		Timeframe:   "1m",
		CloseTimeMS: fixedNow.UnixMilli(),
		Open:        1500, High: 1510, Low: 1495, Close: 1505, Volume: 100,
		Adjusted: true,
	}}); err == nil {
		t.Fatalf("expected error rejecting pre-adjusted bar")
	}

	n, err := gw.IngestBars([]market.Bar{{
		Symbol:      "CN:600519",
		Timeframe:   "1m",
		CloseTimeMS: fixedNow.UnixMilli(),
		Open:        1500, High: 1510, Low: 1495, Close: 1505, Volume: 100,
		Adjusted: false,
		Source:   "cn-edge",
	}})
	if err != nil || n != 1 {
		t.Fatalf("IngestBars failed: n=%d err=%v", n, err)
	}
	if err := gw.Freshness().CheckOpenAndFresh(market.MarketCN); err != nil {
		t.Fatalf("expected CN market to be fresh after IngestBars: %v", err)
	}
}
