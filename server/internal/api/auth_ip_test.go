package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func TestClientIPIgnoresSpoofedForwardedHeaders(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.10:443"
	r.Header.Set("X-Forwarded-For", "1.2.3.4")
	r.Header.Set("CF-Connecting-IP", "9.9.9.9")
	if got := clientIP(r); got != "203.0.113.10" {
		t.Fatalf("public peer should use RemoteAddr host, got %q", got)
	}
}

func TestClientIPTrustsForwardedHeadersFromLoopback(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 198.51.100.8")
	if got := clientIP(r); got != "198.51.100.8" {
		t.Fatalf("loopback proxy should use rightmost XFF hop to prevent spoofing, got %q", got)
	}

	r2 := httptest.NewRequest("GET", "/", nil)
	r2.RemoteAddr = "127.0.0.1:1234"
	r2.Header.Set("CF-Connecting-IP", "198.51.100.7")
	if got := clientIP(r2); got != "198.51.100.7" {
		t.Fatalf("loopback proxy should prefer CF-Connecting-IP, got %q", got)
	}
}

func TestShouldSuppressPushStatuses(t *testing.T) {
	for _, st := range []string{"cooled_down", "archived", "silent_baseline"} {
		if !shouldSuppressPush(st) {
			t.Fatalf("expected pushStatus %q to be suppressed", st)
		}
	}
	for _, st := range []string{"pushed", "digested", ""} {
		if shouldSuppressPush(st) {
			t.Fatalf("expected pushStatus %q not to be suppressed", st)
		}
	}
}

func TestHandleHealthReportsHANodeMetadata(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir + "/health_test.db")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.DefaultConfig()
	cfg.HA.Role = "primary"
	cfg.HA.NodeID = "primary-node"

	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	if got := rec.Header().Get("X-IntelHub-Node"); got != "primary-node" {
		t.Fatalf("expected X-IntelHub-Node=primary-node, got %q", got)
	}
	var report model.HealthReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if !report.OK || report.Role != "primary" || report.NodeID != "primary-node" || report.ReadOnly {
		t.Fatalf("unexpected health report: %+v", report)
	}
}
