package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
	var feishuHits atomic.Int32
	var fcmOAuthHits atomic.Int32
	feishuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feishuHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"StatusCode":0}`))
	}))
	defer feishuSrv.Close()

	// Return 400 on OAuth so the test never dials real fcm.googleapis.com while proving FCM dispatch ran.
	fcmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "oauth") || r.Header.Get("Content-Type") == "application/x-www-form-urlencoded" {
			fcmOAuthHits.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"mock_oauth_stop"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"name":"ok"}`))
	}))
	defer fcmSrv.Close()

	saPath := writeTempFCMServiceAccount(t, fcmSrv.URL+"/oauth/token")
	fcm, err := notifier.NewFCMNotifier(saPath, "test-project")
	if err != nil {
		t.Fatalf("NewFCMNotifier: %v", err)
	}
	feishu := notifier.NewFeishuNotifier(config.NotifyConfig{FeishuWebhook: feishuSrv.URL})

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
		QuietHours:   "",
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
	if feishuHits.Load() != 0 || fcmOAuthHits.Load() != 0 {
		t.Fatalf("expected standby node to suppress quant intent pushes, feishu=%d fcm=%d", feishuHits.Load(), fcmOAuthHits.Load())
	}

	// Primary with non-PENDING status must not send external pushes.
	primarySrv := NewServer(&config.Config{HA: config.HAConfig{Role: "primary"}}, st, NewHub(), nil, nil, feishu, fcm)
	primarySrv.SetNotificationPolicy(model.NotificationPolicy{EnableFeishu: true, MinPushScore: 8, Categories: []string{"finance"}})
	filled := pendingIntent
	filled.IntentID = "INT-TEST-FILLED"
	filled.Status = "FILLED"
	primarySrv.BroadcastQuantIntent(filled)
	primarySrv.Wait()
	if feishuHits.Load() != 0 || fcmOAuthHits.Load() != 0 {
		t.Fatalf("expected non-pending intent to suppress external pushes, feishu=%d fcm=%d", feishuHits.Load(), fcmOAuthHits.Load())
	}

	// Primary with EnableFeishu=false skips Feishu but attempts FCM.
	primarySrv.SetNotificationPolicy(model.NotificationPolicy{EnableFeishu: false, MinPushScore: 8, Categories: []string{"finance"}})
	primarySrv.BroadcastQuantIntent(pendingIntent)
	primarySrv.Wait()
	if feishuHits.Load() != 0 {
		t.Fatalf("expected EnableFeishu=false to skip Feishu, got %d", feishuHits.Load())
	}
	if fcmOAuthHits.Load() != 1 {
		t.Fatalf("expected FCM dispatch attempt once, got %d", fcmOAuthHits.Load())
	}

	// QuietHours skips non-emergency FCM, allows emergency exit through.
	if err := st.UpsertDevice(ctx, model.ClientDevice{
		DeviceID:     "android-quant-1",
		DeviceName:   "Pixel",
		Platform:     "android",
		FCMToken:     "tok-quant-1",
		MinPushScore: 8,
		Categories:   []string{"finance", "ai", "bigtech", "world"},
		QuietHours:   "00:00-23:59",
	}); err != nil {
		t.Fatalf("update quiet hours: %v", err)
	}
	primarySrv.SetNotificationPolicy(model.NotificationPolicy{EnableFeishu: true, MinPushScore: 8, Categories: []string{"finance"}})
	primarySrv.BroadcastQuantIntent(pendingIntent)
	primarySrv.Wait()
	if feishuHits.Load() != 1 {
		t.Fatalf("expected exactly 1 Feishu push for PENDING quant intent, got %d", feishuHits.Load())
	}
	if fcmOAuthHits.Load() != 1 {
		t.Fatalf("expected quiet hours to suppress non-emergency FCM, got %d", fcmOAuthHits.Load())
	}

	emergency := pendingIntent
	emergency.IntentID = "INT-TEST-EMERGENCY"
	emergency.IsEmergencyExit = true
	primarySrv.BroadcastQuantIntent(emergency)
	primarySrv.Wait()
	if fcmOAuthHits.Load() != 2 {
		t.Fatalf("expected emergency exit to bypass quiet hours for FCM, got %d", fcmOAuthHits.Load())
	}
}
