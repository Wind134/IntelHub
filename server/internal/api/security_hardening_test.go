package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"intel-hub/internal/capital"
	"intel-hub/internal/config"
	"intel-hub/internal/store"
)

func TestAnonymousAPIAccessRejectedWhenNoTokenAndNoUsers(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "anon.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := &config.Config{}
	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	h := srv.Handler()

	rr := doJSONReq(t, h, http.MethodGet, "/api/v1/events", "", nil)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for anonymous request when api_token empty and 0 users, got %d %s", rr.Code, rr.Body.String())
	}
}

func TestStaticTokenBruteForceRateLimited(t *testing.T) {
	_, h := newTestEmailServer(t, &fakeMailer{enabled: false})

	var lastCode int
	for i := 0; i < 8; i++ {
		rr := doJSONReq(t, h, http.MethodGet, "/api/v1/auth/me", "wrong-static-token", nil)
		lastCode = rr.Code
	}
	if lastCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after repeated bad static bearer tokens, got %d", lastCode)
	}
}

func TestPasswordResetCooldownDoesNotEnumerateAccount(t *testing.T) {
	fm := &fakeMailer{enabled: true}
	_, h := newTestEmailServer(t, fm)

	rr := doJSONReq(t, h, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username":  "bob",
		"email":     "bob@example.com",
		"password":  "strongPass123",
		"setup_key": "setup-secret-123",
		"platform":  "windows",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("register failed: %d %s", rr.Code, rr.Body.String())
	}

	rr1 := doJSONReq(t, h, http.MethodPost, "/api/v1/auth/password-reset/request", "", map[string]any{
		"identifier": "bob@example.com",
	})
	rr2 := doJSONReq(t, h, http.MethodPost, "/api/v1/auth/password-reset/request", "", map[string]any{
		"identifier": "bob@example.com",
	})
	if rr1.Code != http.StatusOK || rr2.Code != http.StatusOK {
		t.Fatalf("expected neutral 200 on cooldown too (no enumeration oracle), got %d and %d", rr1.Code, rr2.Code)
	}
	if len(fm.sent) != 1 {
		t.Fatalf("expected second request within cooldown not to send another email, got %d", len(fm.sent))
	}
}

func TestGlobalSecurityHeadersAndFTSCap(t *testing.T) {
	_, h := newTestEmailServer(t, &fakeMailer{enabled: false})
	rr := doJSONReq(t, h, http.MethodGet, "/api/v1/health", "", nil)
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options: nosniff")
	}
	if rr.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options: DENY")
	}

	huge := strings.Repeat("alpha ", 100)
	fts := store.BuildFTSQuery(huge)
	if strings.Count(fts, "AND") > 32 {
		t.Fatalf("expected FTS query clauses capped, got %d ANDs", strings.Count(fts, "AND"))
	}
}

func TestCapitalWebSecurityHeadersAndCSRFRejection(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cap.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := &config.Config{
		Server: config.ServerConfig{APIToken: "setup-secret-123"},
	}
	webSrv := capital.NewWebServer(cfg, st, nil)
	h := webSrv.Handler()

	// Security headers present on root
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("expected CSP header on Capital Flow web response")
	}
	if rr.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected X-Frame-Options: DENY on Capital Flow web response")
	}

	// Cross-site POST rejected by CSRF guard
	postReq := httptest.NewRequest(http.MethodPost, "/api/capital/sync", strings.NewReader(`{"market":"all"}`))
	postReq.Host = "capital.example.com"
	postReq.Header.Set("Origin", "https://evil.example.com")
	postReq.Header.Set("Sec-Fetch-Site", "cross-site")
	postReq.Header.Set("Content-Type", "application/json")
	postRR := httptest.NewRecorder()
	h.ServeHTTP(postRR, postReq)
	if postRR.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for cross-site POST, got %d %s", postRR.Code, postRR.Body.String())
	}
}
