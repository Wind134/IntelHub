package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"intel-hub/internal/config"
	"intel-hub/internal/store"
)

func newSecurityTestServer(t *testing.T, configure func(*config.Config)) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.DefaultConfig()
	cfg.Server.APIToken = "secret-api-token"
	cfg.Server.PublicURL = "https://intel.example.com"
	if configure != nil {
		configure(cfg)
	}
	return NewServer(cfg, st, NewHub(), nil, nil, nil, nil), st
}

func TestAuthRejectsQueryTokenOnRegularEndpoints(t *testing.T) {
	srv, _ := newSecurityTestServer(t, nil)
	h := srv.Handler()

	// ?token= must be rejected on REST endpoints.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events?token=secret-api-token", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when passing token in query, got %d", rec.Code)
	}

	// ?token= must also be rejected on /api/v1/stream (only Bearer or ?ticket= is allowed).
	recStream := httptest.NewRecorder()
	reqStream := httptest.NewRequest(http.MethodGet, "/api/v1/stream?token=secret-api-token", nil)
	h.ServeHTTP(recStream, reqStream)
	if recStream.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /api/v1/stream with ?token=, got %d", recStream.Code)
	}

	// Authorization: Bearer header succeeds.
	recOK := httptest.NewRecorder()
	reqOK := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	reqOK.Header.Set("Authorization", "Bearer secret-api-token")
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 with Bearer header, got %d", recOK.Code)
	}
}

func TestCORSAllowlistAndLoopbackPolicy(t *testing.T) {
	srv, _ := newSecurityTestServer(t, func(cfg *config.Config) {
		cfg.Server.AllowedOrigins = []string{"https://app.example.com"}
	})
	h := srv.Handler()

	// Allowed origin gets echoed back.
	recAllow := httptest.NewRecorder()
	reqAllow := httptest.NewRequest(http.MethodOptions, "/api/v1/events", nil)
	reqAllow.Header.Set("Origin", "https://app.example.com")
	h.ServeHTTP(recAllow, reqAllow)
	if recAllow.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for allowed preflight, got %d", recAllow.Code)
	}
	if got := recAllow.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Fatalf("unexpected ACAO header: %q", got)
	}

	// Disallowed origin gets 403 on preflight and no ACAO header.
	recDeny := httptest.NewRecorder()
	reqDeny := httptest.NewRequest(http.MethodOptions, "/api/v1/events", nil)
	reqDeny.Header.Set("Origin", "https://evil.example.com")
	h.ServeHTTP(recDeny, reqDeny)
	if recDeny.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed preflight, got %d", recDeny.Code)
	}
	if got := recDeny.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected empty ACAO header for disallowed origin, got %q", got)
	}

	// Default mode (no explicit AllowedOrigins) allows loopback and PublicURL, rejects third-party.
	srvDefault, _ := newSecurityTestServer(t, nil)
	hDefault := srvDefault.Handler()

	recLoop := httptest.NewRecorder()
	reqLoop := httptest.NewRequest(http.MethodOptions, "/api/v1/events", nil)
	reqLoop.Header.Set("Origin", "http://127.0.0.1:5173")
	hDefault.ServeHTTP(recLoop, reqLoop)
	if recLoop.Code != http.StatusNoContent || recLoop.Header().Get("Access-Control-Allow-Origin") != "http://127.0.0.1:5173" {
		t.Fatalf("expected loopback origin allowed, code=%d acao=%q", recLoop.Code, recLoop.Header().Get("Access-Control-Allow-Origin"))
	}

	recPub := httptest.NewRecorder()
	reqPub := httptest.NewRequest(http.MethodOptions, "/api/v1/events", nil)
	reqPub.Header.Set("Origin", "https://intel.example.com")
	hDefault.ServeHTTP(recPub, reqPub)
	if recPub.Code != http.StatusNoContent {
		t.Fatalf("expected PublicURL origin allowed, got %d", recPub.Code)
	}

	recNoOrigin := httptest.NewRecorder()
	reqNoOrigin := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	hDefault.ServeHTTP(recNoOrigin, reqNoOrigin)
	if got := recNoOrigin.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected no ACAO when Origin header is absent, got %q", got)
	}
}

func TestStreamTicketOneTimeAndWebSocketOriginCheck(t *testing.T) {
	srv, _ := newSecurityTestServer(t, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Request a one-time stream ticket via Authorization header.
	reqTicket, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/stream/ticket", nil)
	if err != nil {
		t.Fatal(err)
	}
	reqTicket.Header.Set("Authorization", "Bearer secret-api-token")
	respTicket, err := http.DefaultClient.Do(reqTicket)
	if err != nil {
		t.Fatal(err)
	}
	defer respTicket.Body.Close()
	if respTicket.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 issuing ticket, got %d", respTicket.StatusCode)
	}
	var issued struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(respTicket.Body).Decode(&issued); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(issued.Ticket, "iht_") {
		t.Fatalf("unexpected ticket format: %q", issued.Ticket)
	}

	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 2. Connect WebSocket with one-time ticket (no Origin header, native client).
	conn, _, err := websocket.Dial(ctx, wsBase+"/api/v1/stream?ticket="+issued.Ticket, nil)
	if err != nil {
		t.Fatalf("expected WebSocket dial with one-time ticket to succeed: %v", err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "done")

	// 3. Replaying the same ticket must fail with 401.
	_, replayResp, replayErr := websocket.Dial(ctx, wsBase+"/api/v1/stream?ticket="+issued.Ticket, nil)
	if replayErr == nil {
		t.Fatalf("expected replayed ticket to be rejected")
	}
	if replayResp != nil && replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed ticket, got %d", replayResp.StatusCode)
	}

	// 4. Connect WebSocket using Authorization header (no Origin).
	connHdr, _, err := websocket.Dial(ctx, wsBase+"/api/v1/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer secret-api-token"}},
	})
	if err != nil {
		t.Fatalf("expected WebSocket dial with Authorization header to succeed: %v", err)
	}
	_ = connHdr.Close(websocket.StatusNormalClosure, "done")

	// 5. Cross-site evil Origin must be rejected (403).
	_, badOrigResp, badOrigErr := websocket.Dial(ctx, wsBase+"/api/v1/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": []string{"Bearer secret-api-token"},
			"Origin":        []string{"https://evil.example.com"},
		},
	})
	if badOrigErr == nil {
		t.Fatalf("expected evil Origin WebSocket connection to be rejected")
	}
	if badOrigResp != nil && badOrigResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for evil Origin WebSocket, got %d", badOrigResp.StatusCode)
	}
}

func TestLoginRunsConstantCostPBKDF2ForUnknownUser(t *testing.T) {
	srv, _ := newSecurityTestServer(t, nil)
	h := srv.Handler()

	// Sanity check DummyPasswordHash matches the 210,000-iteration PBKDF2 format.
	if store.VerifyPassword("any-password", store.DummyPasswordHash) {
		t.Fatalf("dummy hash must never verify true")
	}

	body := []byte(`{"username":"nonexistent-user","password":"wrong-password"}`)
	start := time.Now()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	elapsed := time.Since(start)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unknown user login, got %d", rec.Code)
	}
	// 210k PBKDF2-SHA256 iterations take tens of milliseconds (not microseconds).
	if elapsed < 5*time.Millisecond {
		t.Fatalf("expected dummy PBKDF2 verification to run (>5ms), elapsed=%v", elapsed)
	}
}
