package notifier

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"intel-hub/internal/model"
)

func newTestFCMNotifier(t *testing.T, endpoint string) *FCMNotifier {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	return &FCMNotifier{
		sa: &serviceAccountKey{
			ProjectID:   "test-project",
			ClientEmail: "fcm@test.invalid",
			TokenURI:    endpoint,
		},
		privKey:              priv,
		projectID:            "test-project",
		httpClient:           &http.Client{Timeout: 5 * time.Second},
		sendEndpointOverride: endpoint,
		accessToken:          "cached-oauth-token",
		tokenExp:             time.Now().Add(time.Hour),
	}
}

func TestFCMSendToDevicePayloadAndErrorClassification(t *testing.T) {
	var mode atomic.Int32
	var gotPriority, gotTTL, gotTag string
	var gotDirectBoot bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			var body struct {
				Message struct {
					Android struct {
						Priority     string `json:"priority"`
						TTL          string `json:"ttl"`
						DirectBootOK bool   `json:"direct_boot_ok"`
						Notification struct {
							Tag string `json:"tag"`
						} `json:"notification"`
					} `json:"android"`
				} `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotPriority = body.Message.Android.Priority
			gotTTL = body.Message.Android.TTL
			gotDirectBoot = body.Message.Android.DirectBootOK
			gotTag = body.Message.Android.Notification.Tag
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"projects/test-project/messages/1"}`))
		case 1:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"NotRegistered","details":[{"errorCode":"UNREGISTERED"}]}}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"code":500,"message":"INTERNAL"}}`))
		}
	}))
	defer srv.Close()

	f := newTestFCMNotifier(t, srv.URL)
	dev := model.ClientDevice{DeviceID: "dev-1", FCMToken: "tok-1"}
	ev := &model.IntelEvent{ID: 1, EventCode: "EVT-1", Category: "ai", ZhTitle: "测试事件", ImpactAnalysis: "影响", Score: 9}

	if err := f.SendToDevice(context.Background(), dev, ev); err != nil {
		t.Fatalf("expected success on 200, got %v", err)
	}
	if gotPriority != "HIGH" || gotTTL != "3600s" || !gotDirectBoot || gotTag != "EVT-1" {
		t.Fatalf("unexpected android payload: priority=%q ttl=%q direct_boot=%v tag=%q", gotPriority, gotTTL, gotDirectBoot, gotTag)
	}

	mode.Store(1)
	err404 := f.SendToDevice(context.Background(), dev, ev)
	if !IsUnregisteredFCMError(err404) {
		t.Fatalf("expected IsUnregisteredFCMError true on 404 UNREGISTERED, got %v", err404)
	}

	mode.Store(2)
	err500 := f.SendToDevice(context.Background(), dev, ev)
	if err500 == nil || IsUnregisteredFCMError(err500) {
		t.Fatalf("expected non-unregistered error on 500, got %v", err500)
	}
}
