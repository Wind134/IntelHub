package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"intel-hub/internal/authguard"
	"intel-hub/internal/capital"
	"intel-hub/internal/config"
	"intel-hub/internal/model"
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

func TestSharedAuthLimiterAcrossListenersAndCapitalLogoutRevocation(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "shared_auth.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.DefaultConfig()
	cfg.Server.APIToken = "setup-secret-123"
	user, err := st.CreateUserWithEmail(t.Context(), "alice", "Alice", "alice@example.com", "strongPass123")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	lim := authguard.NewLoginLimiter()
	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	srv.SetAuthLimiter(lim)
	mainHandler := srv.Handler()

	webSrv := capital.NewWebServer(cfg, st, nil)
	webSrv.SetAuthLimiter(lim)
	var revokedUserID int64
	var revokedToken string
	webSrv.SetOnSessionRevoked(func(uid int64, rawTok string) {
		revokedUserID = uid
		revokedToken = rawTok
		srv.RevokeSessionRealtime(uid, rawTok)
	})
	capHandler := webSrv.Handler()

	// 3 failed logins on main API + 2 failed logins on Capital Web = 5 failures -> shared lockout!
	for i := 0; i < 3; i++ {
		rr := doJSONReq(t, mainHandler, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
			"username": "alice",
			"password": "wrong",
		})
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("main fail %d expected 401, got %d", i+1, rr.Code)
		}
	}
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"alice","password":"wrong"}`))
		req.RemoteAddr = "198.51.100.42:50000"
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		capHandler.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("capital fail %d expected 401, got %d", i+1, rr.Code)
		}
	}
	// Next attempt on main API with same account must hit shared 429 lockout even from a different IP.
	lockReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"alice","password":"strongPass123"}`))
	lockReq.RemoteAddr = "203.0.113.99:40000"
	lockReq.Header.Set("Content-Type", "application/json")
	lockRR := httptest.NewRecorder()
	mainHandler.ServeHTTP(lockRR, lockReq)
	if lockRR.Code != http.StatusTooManyRequests {
		t.Fatalf("expected cross-listener 429 lockout, got %d %s", lockRR.Code, lockRR.Body.String())
	}

	// Verify Capital Web logout invokes onSessionRevoked with the active session's user ID & token.
	tok, _, err := st.CreateSession(t.Context(), user.ID, "web", "web")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+tok)
	logoutRR := httptest.NewRecorder()
	capHandler.ServeHTTP(logoutRR, logoutReq)
	if logoutRR.Code != http.StatusOK {
		t.Fatalf("logout expected 200, got %d %s", logoutRR.Code, logoutRR.Body.String())
	}
	if revokedUserID != user.ID || revokedToken != tok {
		t.Fatalf("expected onSessionRevoked(uid=%d, tok=%q), got uid=%d tok=%q", user.ID, tok, revokedUserID, revokedToken)
	}
}

func TestBudgetPolicyUpdateAndOverviewTrippedState(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "budget.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.DefaultConfig()
	cfg.Server.APIToken = "budget-secret-tok"
	cfg.Budget.MonthlyCapUSD = 2.80
	cfg.Budget.TwitterCapUSD = 2.50

	if err := st.RecordAPIBudget(t.Context(), "llm_scorer", 10, 50000, 4.25); err != nil {
		t.Fatalf("record budget: %v", err)
	}

	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	h := srv.Handler()

	// 1. Default policy trips overview at $4.25 >= $2.80
	rr1 := doJSONReq(t, h, http.MethodGet, "/api/v1/system/overview", "budget-secret-tok", nil)
	if rr1.Code != http.StatusOK {
		t.Fatalf("overview expected 200, got %d %s", rr1.Code, rr1.Body.String())
	}
	var ov1 model.SystemOverview
	if err := json.Unmarshal(rr1.Body.Bytes(), &ov1); err != nil || !ov1.Budget.Tripped {
		t.Fatalf("expected initial budget tripped, got %+v err=%v", ov1.Budget, err)
	}

	// 2. PATCH budget policy to raise monthly cap to $20 and disable LLM enforcement
	rrPatch := doJSONReq(t, h, http.MethodPatch, "/api/v1/settings/budget", "budget-secret-tok", map[string]any{
		"enabled":         true,
		"monthly_cap_usd": 20.0,
		"twitter_cap_usd": 5.0,
		"enforce_on_llm":  false,
	})
	if rrPatch.Code != http.StatusOK {
		t.Fatalf("patch budget expected 200, got %d %s", rrPatch.Code, rrPatch.Body.String())
	}
	var gotPol model.BudgetPolicy
	if err := json.Unmarshal(rrPatch.Body.Bytes(), &gotPol); err != nil || gotPol.MonthlyCapUSD != 20.0 || gotPol.EnforceOnLLM {
		t.Fatalf("unexpected patched budget policy: %+v err=%v", gotPol, err)
	}

	// 3. GET persisted setting & overview now untripped
	rrGet := doJSONReq(t, h, http.MethodGet, "/api/v1/settings/budget", "budget-secret-tok", nil)
	if rrGet.Code != http.StatusOK {
		t.Fatalf("get budget expected 200, got %d", rrGet.Code)
	}
	rr2 := doJSONReq(t, h, http.MethodGet, "/api/v1/system/overview", "budget-secret-tok", nil)
	var ov2 model.SystemOverview
	if err := json.Unmarshal(rr2.Body.Bytes(), &ov2); err != nil || ov2.Budget.Tripped || ov2.Budget.MonthlyCapUSD != 20.0 {
		t.Fatalf("expected untripped overview with 20.0 cap, got %+v err=%v", ov2.Budget, err)
	}

	// 4. Disabling circuit breaker sets effective cap to 0 and clears tripped even if cap is small
	rrOff := doJSONReq(t, h, http.MethodPatch, "/api/v1/settings/budget", "budget-secret-tok", map[string]any{
		"enabled":         false,
		"monthly_cap_usd": 2.8,
		"twitter_cap_usd": 2.5,
		"enforce_on_llm":  true,
	})
	if rrOff.Code != http.StatusOK {
		t.Fatalf("disable budget expected 200, got %d", rrOff.Code)
	}
	rr3 := doJSONReq(t, h, http.MethodGet, "/api/v1/system/overview", "budget-secret-tok", nil)
	var ov3 model.SystemOverview
	if err := json.Unmarshal(rr3.Body.Bytes(), &ov3); err != nil || ov3.Budget.Tripped || ov3.Budget.MonthlyCapUSD != 0 {
		t.Fatalf("expected disabled breaker to untrip overview with 0 effective cap, got %+v err=%v", ov3.Budget, err)
	}
}
