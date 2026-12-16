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
