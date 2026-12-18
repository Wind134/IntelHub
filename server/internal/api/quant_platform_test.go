package api

import (
	"context"
	"encoding/json"
	"net/http"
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
