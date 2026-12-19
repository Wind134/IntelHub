package quant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

func TestConnectorManagerEncryptionRedactionHotReloadAndProbe(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "conn.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	led := ledger.NewRepo(st)
	_ = led.Migrate()
	svc := NewService(st, nil)
	gw := NewGateway(svc, led, market.NewFreshnessGuard(nil), market.NewBarStore(100, nil), nil)

	var subMu sync.Mutex
	var subscribedSyms []string
	futuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"trd_env": map[string]any{
					"dry_run":          true,
					"trd_env":          "SIMULATE",
					"enabled":          true,
					"opend_connected":  true,
					"captcha_required": false,
					"lv1_hk":           true,
					"lv1_us":           false,
				},
				"quota": map[string]any{
					"total_used": 42,
					"max_total":  300,
				},
			})
		case "/subscribe":
			var body struct {
				Symbols []string `json:"symbols"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			subMu.Lock()
			subscribedSyms = append([]string(nil), body.Symbols...)
			subMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"subscribed": body.Symbols,
				"quota": map[string]any{
					"total_used": len(body.Symbols),
					"max_total":  300,
				},
			})
		case "/trd-env":
			if r.Header.Get("Authorization") != "Bearer secret-futu-tok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"dry_run": true, "trd_env": "SIMULATE"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer futuSrv.Close()

	mgr := NewConnectorManager(st, gw, svc, "test-master-secret")
	sum, err := mgr.SaveAndApply(ctx, "futu", ConnectorUpdateRequest{
		Enabled:     true,
		BaseURL:     futuSrv.URL,
		BearerToken: "secret-futu-tok",
		OpenDHost:   "127.0.0.1",
		OpenDPort:   11111,
	})
	if err != nil {
		t.Fatalf("SaveAndApply futu failed: %v", err)
	}
	if !sum.Online || !sum.HasToken || strings.Contains(sum.TokenMask, "secret-futu-tok") || sum.QuotaUsed != 42 || sum.QuotaMax != 300 {
		t.Fatalf("unexpected redacted summary: %+v", sum)
	}

	// Verify persisted value in SQLite is encrypted (no plaintext token in settings table).
	rawEnc, err := st.GetSetting(ctx, settingKeyConnectorsEnc)
	if err != nil || rawEnc == "" || strings.Contains(rawEnc, "secret-futu-tok") {
		t.Fatalf("expected encrypted connector blob without plaintext token")
	}

	// Verify hot-reload registered adapter on Gateway.
	gw.mu.RLock()
	ad := gw.adapters["futu"]
	gw.mu.RUnlock()
	if ad == nil {
		t.Fatalf("expected futu adapter registered after SaveAndApply")
	}

	// Reload into a brand-new manager to verify decryption across restarts.
	gw2 := NewGateway(NewService(st, nil), led, market.NewFreshnessGuard(nil), market.NewBarStore(100, nil), nil)
	mgr2 := NewConnectorManager(st, gw2, nil, "test-master-secret")
	mgr2.LoadAndApply(ctx)
	badProbe, _ := mgr2.TestConnector(ctx, "futu", &ConnectorUpdateRequest{BearerToken: "wrong-token"})
	if badProbe.OK {
		t.Fatalf("expected wrong token probe to fail")
	}
	goodProbe, _ := mgr2.TestConnector(ctx, "futu", nil)
	if !goodProbe.OK || goodProbe.TrdEnv != "SIMULATE" || !goodProbe.OpenDConnected || !goodProbe.LV1HK || goodProbe.LV1US {
		t.Fatalf("expected persisted token probe success with LV1 diagnostics, got %+v", goodProbe)
	}

	// Explicit SyncFutuSubscriptions forwards only HK/US symbols to /subscribe.
	syncRes, serr := mgr.SyncFutuSubscriptions(ctx, []string{"HK:00700.HK", "US:NVDA.US", "CN:600519.SH"})
	if serr != nil {
		t.Fatalf("SyncFutuSubscriptions failed: %v", serr)
	}
	subMu.Lock()
	symsSnap := append([]string(nil), subscribedSyms...)
	subMu.Unlock()
	if len(symsSnap) < 2 || syncRes["quota_max"] != 300 {
		t.Fatalf("unexpected subscribe sync: syms=%v res=%+v", symsSnap, syncRes)
	}
	for _, s := range symsSnap {
		if !strings.HasPrefix(s, "HK:") && !strings.HasPrefix(s, "US:") {
			t.Fatalf("expected only HK/US subscribed to futu, got %q", s)
		}
	}

	// Disabling hot-unregisters adapter.
	_, err = mgr.SaveAndApply(ctx, "futu", ConnectorUpdateRequest{Enabled: false, BaseURL: futuSrv.URL})
	if err != nil {
		t.Fatalf("disable futu failed: %v", err)
	}
	gw.mu.RLock()
	adAfter := gw.adapters["futu"]
	gw.mu.RUnlock()
	if adAfter != nil {
		t.Fatalf("expected futu adapter unregistered when disabled")
	}
}
