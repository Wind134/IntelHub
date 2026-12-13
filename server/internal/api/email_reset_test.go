package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"intel-hub/internal/config"
	"intel-hub/internal/notifier"
	"intel-hub/internal/store"
)

type fakeMailer struct {
	enabled bool
	sent    []struct {
		to      string
		purpose string
		code    string
	}
}

func (f *fakeMailer) Enabled() bool { return f.enabled }

func (f *fakeMailer) SendCode(_ context.Context, toEmail, purpose, code string, _ int) error {
	f.sent = append(f.sent, struct {
		to      string
		purpose string
		code    string
	}{to: toEmail, purpose: purpose, code: code})
	return nil
}

func newTestEmailServer(t *testing.T, m notifier.Mailer) (*Server, http.Handler) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		Server: config.ServerConfig{APIToken: "setup-secret-123"},
	}
	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	srv.SetMailer(m)
	return srv, srv.Handler()
}

func doJSONReq(t *testing.T, h http.Handler, method, path, bearer string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestEmailBindAndPasswordResetFlow(t *testing.T) {
	fm := &fakeMailer{enabled: true}
	_, h := newTestEmailServer(t, fm)

	// 1. Register a legacy-style account without email
	rr := doJSONReq(t, h, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"username":  "ping",
		"password":  "oldPass1234",
		"setup_key": "setup-secret-123",
		"platform":  "windows",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("register failed: %d %s", rr.Code, rr.Body.String())
	}
	var regResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &regResp)
	if regResp.Token == "" {
		t.Fatalf("expected session token")
	}

	// Save encrypted cloud preferences so we can assert they survive password reset intact.
	rr = doJSONReq(t, h, http.MethodPut, "/api/v1/auth/preferences", regResp.Token, map[string]any{
		"theme_mode":     "dark",
		"ui_font_family": "MiSans",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("save prefs failed: %d %s", rr.Code, rr.Body.String())
	}

	// 2. Bind email via 6-digit verification code
	rr = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/email/send-code", regResp.Token, map[string]any{
		"email": "Ping@MoomooTrade.cfd",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("send bind code failed: %d %s", rr.Code, rr.Body.String())
	}
	if len(fm.sent) != 1 || fm.sent[0].purpose != "bind_email" || fm.sent[0].to != "ping@moomootrade.cfd" {
		t.Fatalf("unexpected mailer dispatch: %+v", fm.sent)
	}
	bindCode := fm.sent[0].code

	// Immediate retry hits 60s cooldown
	rr = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/email/send-code", regResp.Token, map[string]any{
		"email": "ping@moomootrade.cfd",
	})
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("expected cooldown 429, got %d %s", rr.Code, rr.Body.String())
	}

	// Confirm email binding
	rr = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/email/confirm", regResp.Token, map[string]any{
		"email": "ping@moomootrade.cfd",
		"code":  bindCode,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("confirm bind email failed: %d %s", rr.Code, rr.Body.String())
	}

	// 3. Request password reset for unknown identifier -> neutral 200 anti-enumeration
	rr = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/password-reset/request", "", map[string]any{
		"identifier": "nonexistent@example.com",
	})
	if rr.Code != http.StatusOK || len(fm.sent) != 1 {
		t.Fatalf("expected neutral 200 with no email sent, got %d sent=%d", rr.Code, len(fm.sent))
	}

	// Request password reset by bound email
	rr = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/password-reset/request", "", map[string]any{
		"identifier": "ping@moomootrade.cfd",
	})
	if rr.Code != http.StatusOK || len(fm.sent) != 2 || fm.sent[1].purpose != "reset_password" {
		t.Fatalf("reset request failed: %d sent=%+v", rr.Code, fm.sent)
	}
	resetCode := fm.sent[1].code

	// Wrong code rejected
	rr = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/password-reset/confirm", "", map[string]any{
		"identifier":   "ping",
		"code":         "000000",
		"new_password": "newPass5678",
	})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on wrong code, got %d", rr.Code)
	}

	// Correct code resets password & revokes old session
	rr = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/password-reset/confirm", "", map[string]any{
		"identifier":   "ping",
		"code":         resetCode,
		"new_password": "newPass5678",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("reset confirm failed: %d %s", rr.Code, rr.Body.String())
	}

	// Old session token must now be invalid
	rr = doJSONReq(t, h, http.MethodGet, "/api/v1/auth/me", regResp.Token, nil)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected old token revoked (401), got %d", rr.Code)
	}

	// Login with email + new password succeeds and preserves encrypted cloud preferences
	rr = doJSONReq(t, h, http.MethodPost, "/api/v1/auth/login", "", map[string]any{
		"username": "ping@moomootrade.cfd",
		"password": "newPass5678",
		"platform": "android",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("login with email + new password failed: %d %s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), `"ui_font_family":"MiSans"`) {
		t.Fatalf("expected encrypted preferences preserved after reset, got: %s", rr.Body.String())
	}
}

func TestResendMailerHTTPRequest(t *testing.T) {
	var gotAuth string
	var gotBody map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"re_test_123"}`))
	}))
	defer ts.Close()

	m := notifier.NewResendMailer(config.MailConfig{
		ResendAPIKey: "re_secret_key",
		ResendURL:    ts.URL,
		From:         "informationHub <noreply@moomootrade.cfd>",
	})
	if !m.Enabled() {
		t.Fatalf("expected ResendMailer enabled")
	}
	if err := m.SendCode(context.Background(), "alice@example.com", "reset_password", "654321", 10); err != nil {
		t.Fatalf("SendCode failed: %v", err)
	}
	if gotAuth != "Bearer re_secret_key" {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	subj, _ := gotBody["subject"].(string)
	if !strings.Contains(subj, "654321") {
		t.Fatalf("expected code in subject, got %q", subj)
	}
}
