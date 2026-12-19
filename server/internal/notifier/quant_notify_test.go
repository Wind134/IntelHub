package notifier

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/ledger"
	"intel-hub/internal/market"
	"intel-hub/internal/model"
)

func TestFCMSendQuantIntentPayloadAndUnregistered(t *testing.T) {
	var mode atomic.Int32
	var gotChannel, gotPriority, gotTTL, gotTag, gotIntentID, gotEventType, gotTitle string
	var gotDirectBoot bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			var body struct {
				Message struct {
					Notification struct {
						Title string `json:"title"`
						Body  string `json:"body"`
					} `json:"notification"`
					Data    map[string]string `json:"data"`
					Android struct {
						Priority     string `json:"priority"`
						TTL          string `json:"ttl"`
						DirectBootOK bool   `json:"direct_boot_ok"`
						Notification struct {
							ChannelID string `json:"channel_id"`
							Tag       string `json:"tag"`
						} `json:"notification"`
					} `json:"android"`
				} `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotTitle = body.Message.Notification.Title
			gotEventType = body.Message.Data["event_type"]
			gotIntentID = body.Message.Data["quant_intent_id"]
			gotPriority = body.Message.Android.Priority
			gotTTL = body.Message.Android.TTL
			gotDirectBoot = body.Message.Android.DirectBootOK
			gotChannel = body.Message.Android.Notification.ChannelID
			gotTag = body.Message.Android.Notification.Tag
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"projects/test-project/messages/2"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"NotRegistered","details":[{"errorCode":"UNREGISTERED"}]}}`))
		}
	}))
	defer srv.Close()

	f := newTestFCMNotifier(t, srv.URL)
	dev := model.ClientDevice{DeviceID: "dev-quant", FCMToken: "tok-quant"}
	it := ledger.OrderIntent{
		IntentID:  "INT-QA-01",
		AccountID: "cn_shadow",
		Symbol:    "CN:600519.SH",
		Market:    market.MarketCN,
		Side:      "BUY",
		Qty:       100,
		RefPrice:  1520,
		StopLoss:  1495,
		Status:    "PENDING",
		Rationale: "多周期共振放量突破",
		ExpiresAt: time.Now().Add(5 * time.Minute).Unix(),
	}

	if err := f.SendQuantIntentToDevice(context.Background(), dev, it); err != nil {
		t.Fatalf("expected success on 200, got %v", err)
	}
	if gotChannel != "intel_critical" || gotPriority != "HIGH" || gotTTL != "300s" || !gotDirectBoot {
		t.Fatalf("unexpected android config: channel=%q priority=%q ttl=%q direct_boot=%v", gotChannel, gotPriority, gotTTL, gotDirectBoot)
	}
	if gotTag != "quant:INT-QA-01" || gotIntentID != "INT-QA-01" || gotEventType != "quant.intent" {
		t.Fatalf("unexpected quant routing fields: tag=%q intent_id=%q event_type=%q", gotTag, gotIntentID, gotEventType)
	}
	if !strings.Contains(gotTitle, "CN:600519.SH") {
		t.Fatalf("expected title to contain symbol, got %q", gotTitle)
	}

	mode.Store(1)
	err404 := f.SendQuantIntentToDevice(context.Background(), dev, it)
	if !IsUnregisteredFCMError(err404) {
		t.Fatalf("expected ErrFCMTokenUnregistered on 404, got %v", err404)
	}
}

func TestFeishuSendQuantIntentCard(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"StatusCode":0}`))
	}))
	defer srv.Close()

	f := NewFeishuNotifier(config.NotifyConfig{FeishuWebhook: srv.URL})
	it := ledger.OrderIntent{
		IntentID:       "INT-FS-01",
		AccountID:      "futu_sim",
		Symbol:         "US:AAPL.US",
		Market:         market.MarketUS,
		Side:           "BUY",
		Qty:            10,
		RefPrice:       215.5,
		LimitPrice:     216.0,
		StopLoss:       210.0,
		RiskPct:        0.8,
		MaxSlippagePct: 1.0,
		Status:         "PENDING",
		Rationale:      "30m/5m resonance",
		ExpiresAt:      time.Now().Add(5 * time.Minute).Unix(),
	}

	if err := f.SendQuantIntentCard(context.Background(), it); err != nil {
		t.Fatalf("SendQuantIntentCard failed: %v", err)
	}
	for _, want := range []string{"US:AAPL.US", "INT-FS-01", "5 分钟有效", "10", "215.50"} {
		if !strings.Contains(gotBody, want) {
			t.Fatalf("expected feishu payload to contain %q, got %s", want, gotBody)
		}
	}
}
