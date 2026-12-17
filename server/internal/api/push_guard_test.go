package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/notifier"
	"intel-hub/internal/store"
)

func writeTempFCMServiceAccount(t *testing.T, tokenURI string) string {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	payload, _ := json.Marshal(map[string]string{
		"project_id":   "test-project",
		"client_email": "fcm@test.invalid",
		"private_key":  pemStr,
		"token_uri":    tokenURI,
	})
	p := filepath.Join(t.TempDir(), "sa.json")
	if err := os.WriteFile(p, payload, 0o600); err != nil {
		t.Fatalf("write sa json: %v", err)
	}
	return p
}

func TestStandbyServerSuppressesExternalPushDispatch(t *testing.T) {
	var hits atomic.Int32
	mockPush := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"StatusCode":0}`))
	}))
	defer mockPush.Close()

	saPath := writeTempFCMServiceAccount(t, mockPush.URL)
	fcm, err := notifier.NewFCMNotifier(saPath, "test-project")
	if err != nil {
		t.Fatalf("NewFCMNotifier: %v", err)
	}
	feishu := notifier.NewFeishuNotifier(config.NotifyConfig{FeishuWebhook: mockPush.URL})

	st, err := store.Open(filepath.Join(t.TempDir(), "standby_guard.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertDevice(ctx, model.ClientDevice{
		DeviceID:     "android-1",
		DeviceName:   "Pixel",
		Platform:     "android",
		FCMToken:     "tok-abc",
		MinPushScore: 8,
		Categories:   []string{"finance", "ai", "bigtech", "world"},
	}); err != nil {
		t.Fatalf("upsert device: %v", err)
	}

	ev := &model.IntelEvent{
		ID:             101,
		EventCode:      "EVT-20261216-101",
		Category:       "ai",
		ZhTitle:        "测试重大事件",
		ImpactAnalysis: "测试影响",
		Score:          9,
		PushStatus:     "pushed",
	}

	// Standby must never dispatch Feishu or FCM.
	standbySrv := NewServer(&config.Config{
		HA: config.HAConfig{Role: "standby"},
	}, st, NewHub(), nil, nil, feishu, fcm)
	standbySrv.SetNotificationPolicy(model.NotificationPolicy{
		MinPushScore:           8,
		Categories:             []string{"finance", "ai", "bigtech", "world"},
		EnableFeishu:           true,
		EnableVerificationPush: true,
	})
	standbySrv.OnEventCreated(ctx, ev)
	standbySrv.OnEventMajorUpdate(ctx, ev, "重大进展")
	standbySrv.OnEventVerified(ctx, ev)
	time.Sleep(150 * time.Millisecond)

	if got := hits.Load(); got != 0 {
		t.Fatalf("expected standby server to suppress all external push calls, got %d hits", got)
	}

	// Control check: primary role with identical dependencies attempts external push.
	primarySrv := NewServer(&config.Config{
		HA: config.HAConfig{Role: "primary"},
	}, st, NewHub(), nil, nil, feishu, fcm)
	primarySrv.SetNotificationPolicy(model.NotificationPolicy{
		MinPushScore: 8,
		Categories:   []string{"finance", "ai", "bigtech", "world"},
		EnableFeishu: true,
	})
	primarySrv.OnEventCreated(ctx, ev)

	deadline := time.Now().Add(2 * time.Second)
	for hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if hits.Load() == 0 {
		t.Fatalf("expected primary server control check to attempt external push")
	}
}

func TestPushSourceScopePolicy(t *testing.T) {
	firsthandEv := &model.IntelEvent{
		ID:         1,
		EventCode:  "EVT-20261217-001",
		Category:   "finance",
		SourceName: "一手 · SEC 8-K",
		Score:      8,
	}
	secondary8Ev := &model.IntelEvent{
		ID:         2,
		EventCode:  "EVT-20261217-002",
		Category:   "finance",
		SourceName: "Reuters",
		Score:      8,
	}
	secondary9Ev := &model.IntelEvent{
		ID:         3,
		EventCode:  "EVT-20261217-003",
		Category:   "finance",
		SourceName: "Reuters",
		Score:      9,
	}
	capEv := &model.IntelEvent{
		ID:         4,
		EventCode:  "CAP-20261217-001",
		Category:   "finance",
		SourceName: "资金面 · 异动预警",
		Score:      7,
	}

	// 1. Matrix check on ShouldPushBySourceScope
	cases := []struct {
		scope string
		ev    *model.IntelEvent
		want  bool
	}{
		{"firsthand_only", firsthandEv, true},
		{"firsthand_only", secondary8Ev, false},
		{"firsthand_only", secondary9Ev, false},
		{"firsthand_only", capEv, true},
		{"firsthand_plus_p1", firsthandEv, true},
		{"firsthand_plus_p1", secondary8Ev, false},
		{"firsthand_plus_p1", secondary9Ev, true},
		{"firsthand_plus_p1", capEv, true},
		{"all", firsthandEv, true},
		{"all", secondary8Ev, true},
		{"all", secondary9Ev, true},
		{"all", capEv, true},
	}
	for _, tc := range cases {
		got := model.ShouldPushBySourceScope(model.NotificationPolicy{PushSourceScope: tc.scope}, tc.ev)
		if got != tc.want {
			t.Fatalf("scope=%s ev=%s(score=%d): got %v, want %v", tc.scope, tc.ev.SourceName, tc.ev.Score, got, tc.want)
		}
	}

	// 2. End-to-end OnEventCreated check on primary server with firsthand_plus_p1
	var hits atomic.Int32
	mockPush := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"StatusCode":0}`))
	}))
	defer mockPush.Close()

	feishu := notifier.NewFeishuNotifier(config.NotifyConfig{FeishuWebhook: mockPush.URL})
	st, err := store.Open(filepath.Join(t.TempDir(), "scope_guard.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	srv := NewServer(&config.Config{HA: config.HAConfig{Role: "primary"}}, st, NewHub(), nil, nil, feishu, nil)
	srv.SetNotificationPolicy(model.NotificationPolicy{
		MinPushScore:    8,
		Categories:      []string{"finance", "ai", "bigtech", "world"},
		EnableFeishu:    true,
		PushSourceScope: "firsthand_plus_p1",
	})

	ctx := context.Background()
	srv.OnEventCreated(ctx, secondary8Ev)
	time.Sleep(120 * time.Millisecond)
	if hits.Load() != 0 {
		t.Fatalf("expected secondary score 8 suppressed under firsthand_plus_p1, got %d hits", hits.Load())
	}

	srv.OnEventCreated(ctx, firsthandEv)
	deadline := time.Now().Add(2 * time.Second)
	for hits.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected firsthand score 8 pushed under firsthand_plus_p1, got %d hits", hits.Load())
	}

	srv.OnEventCreated(ctx, secondary9Ev)
	deadline = time.Now().Add(2 * time.Second)
	for hits.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected secondary score 9 P1 fallback pushed, got %d hits", hits.Load())
	}
}

func TestStockWatchlistEndpoints(t *testing.T) {
	// Verify symbol normalization rules
	if m, s := model.NormalizeStockSymbol("", "nvda"); m != "us" || s != "NVDA" {
		t.Fatalf("unexpected us normalization: %q %q", m, s)
	}
	if m, s := model.NormalizeStockSymbol("", "700"); m != "hk" || s != "00700" {
		t.Fatalf("unexpected hk normalization: %q %q", m, s)
	}
	if m, s := model.NormalizeStockSymbol("", "600519"); m != "cn" || s != "600519" {
		t.Fatalf("unexpected cn normalization: %q %q", m, s)
	}
	if m, s := model.NormalizeStockSymbol("", "   "); m != "" || s != "" {
		t.Fatalf("expected empty normalization on blank input, got %q %q", m, s)
	}

	srv, h := newTestEmailServer(t, &fakeMailer{enabled: false})
	var changedCount atomic.Int32
	srv.SetOnStockWatchlistChanged(func(context.Context) {
		changedCount.Add(1)
	})
	tok := "setup-secret-123"

	// Blank symbol rejected
	badRR := doJSONReq(t, h, http.MethodPost, "/api/v1/watchlist/stocks", tok, map[string]any{
		"symbol": "  ",
	})
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty symbol, got %d", badRR.Code)
	}

	// Add stocks
	for _, body := range []map[string]any{
		{"symbol": "nvda", "name": "NVIDIA"},
		{"symbol": "700", "name": "腾讯控股"},
		{"symbol": "600519"},
	} {
		rr := doJSONReq(t, h, http.MethodPost, "/api/v1/watchlist/stocks", tok, body)
		if rr.Code != http.StatusOK {
			t.Fatalf("POST watchlist failed: %d %s", rr.Code, rr.Body.String())
		}
	}
	if changedCount.Load() != 3 {
		t.Fatalf("expected 3 watchlist change callbacks after 3 adds, got %d", changedCount.Load())
	}

	// List stocks
	listRR := doJSONReq(t, h, http.MethodGet, "/api/v1/watchlist/stocks", tok, nil)
	if listRR.Code != http.StatusOK {
		t.Fatalf("GET watchlist failed: %d %s", listRR.Code, listRR.Body.String())
	}
	var listResp struct {
		Items []model.StockWatchItem `json:"items"`
	}
	if err := json.Unmarshal(listRR.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list resp: %v", err)
	}
	if len(listResp.Items) != 3 {
		t.Fatalf("expected 3 watchlist items, got %d", len(listResp.Items))
	}

	// Delete stock
	delRR := doJSONReq(t, h, http.MethodDelete, "/api/v1/watchlist/stocks/hk/00700", tok, nil)
	if delRR.Code != http.StatusOK {
		t.Fatalf("DELETE watchlist failed: %d %s", delRR.Code, delRR.Body.String())
	}
	if changedCount.Load() != 4 {
		t.Fatalf("expected 4 callbacks after delete, got %d", changedCount.Load())
	}

	listAfter := doJSONReq(t, h, http.MethodGet, "/api/v1/watchlist/stocks", tok, nil)
	if err := json.Unmarshal(listAfter.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode listAfter: %v", err)
	}
	if len(listResp.Items) != 2 {
		t.Fatalf("expected 2 items after delete, got %d", len(listResp.Items))
	}

	// Quant REST endpoints HTTP roundtrip
	qOv := doJSONReq(t, h, http.MethodGet, "/api/v1/quant/overview", tok, nil)
	if qOv.Code != http.StatusOK || !strings.Contains(qOv.Body.String(), `"dry_run_only":true`) {
		t.Fatalf("GET /api/v1/quant/overview failed: %d %s", qOv.Code, qOv.Body.String())
	}
	qPatch := doJSONReq(t, h, http.MethodPatch, "/api/v1/quant/risk", tok, map[string]any{
		"dry_run_only":       true,
		"max_open_trades":    4,
		"max_stake_usd":      600,
		"max_daily_loss_pct": 2.5,
		"max_drawdown_pct":   9.0,
		"active_strategy":    "FundingRateMeanReversion",
		"exchange":           "okx",
	})
	if qPatch.Code != http.StatusOK || !strings.Contains(qPatch.Body.String(), "FundingRateMeanReversion") {
		t.Fatalf("PATCH /api/v1/quant/risk failed: %d %s", qPatch.Code, qPatch.Body.String())
	}
	qKS := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/kill-switch", tok, map[string]any{"active": true})
	if qKS.Code != http.StatusOK || !strings.Contains(qKS.Body.String(), `"kill_switch_active":true`) {
		t.Fatalf("POST /api/v1/quant/kill-switch failed: %d %s", qKS.Code, qKS.Body.String())
	}
	qCtrl := doJSONReq(t, h, http.MethodPost, "/api/v1/quant/control", tok, map[string]any{"action": "start"})
	if qCtrl.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when starting while kill-switch active, got %d %s", qCtrl.Code, qCtrl.Body.String())
	}
}
