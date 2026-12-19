package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/model"
	"intel-hub/internal/notifier"
	"intel-hub/internal/store"
)

func TestBroadcastQuantIntentPushGuards(t *testing.T) {
	var pushHits atomic.Int32
	mockPush := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pushHits.Add(1)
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

	st, err := store.Open(filepath.Join(t.TempDir(), "quant_notify.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertDevice(ctx, model.ClientDevice{
		DeviceID:     "android-quant-1",
		DeviceName:   "Pixel",
		Platform:     "android",
		FCMToken:     "tok-quant-1",
		MinPushScore: 8,
		Categories:   []string{"finance", "ai", "bigtech", "world"},
	}); err != nil {
		t.Fatalf("upsert device: %v", err)
	}

	pendingIntent := ledger.OrderIntent{
		IntentID:  "INT-TEST-PENDING",
		AccountID: "cn_shadow",
		Symbol:    "CN:600519.SH",
		Market:    market.MarketCN,
		Side:      "BUY",
		Qty:       100,
		RefPrice:  1520,
		Status:    "PENDING",
		ExpiresAt: time.Now().Add(5 * time.Minute).Unix(),
	}

	// Standby must broadcast WS but suppress external pushes.
	standbyHub := NewHub()
	standbySrv := NewServer(&config.Config{HA: config.HAConfig{Role: "standby"}}, st, standbyHub, nil, nil, feishu, fcm)
	standbySrv.SetNotificationPolicy(model.NotificationPolicy{EnableFeishu: true, MinPushScore: 8, Categories: []string{"finance"}})
	standbySrv.BroadcastQuantIntent(pendingIntent)
	standbySrv.Wait()
	if got := pushHits.Load(); got != 0 {
		t.Fatalf("expected standby node to suppress quant intent pushes, got %d hits", got)
	}

	// Primary with non-PENDING status must not send external pushes.
	primarySrv := NewServer(&config.Config{HA: config.HAConfig{Role: "primary"}}, st, NewHub(), nil, nil, feishu, fcm)
	primarySrv.SetNotificationPolicy(model.NotificationPolicy{EnableFeishu: true, MinPushScore: 8, Categories: []string{"finance"}})
	filled := pendingIntent
	filled.IntentID = "INT-TEST-FILLED"
	filled.Status = "FILLED"
	primarySrv.BroadcastQuantIntent(filled)
	primarySrv.Wait()
	if got := pushHits.Load(); got != 0 {
		t.Fatalf("expected non-pending intent to suppress external pushes, got %d hits", got)
	}

	// Primary with PENDING status dispatches Feishu (and attempts FCM oauth/send).
	primarySrv.BroadcastQuantIntent(pendingIntent)
	primarySrv.Wait()
	if got := pushHits.Load(); got < 1 {
		t.Fatalf("expected primary node to dispatch external push for PENDING quant intent, got %d hits", got)
	}
}
