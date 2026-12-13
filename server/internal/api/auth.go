package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/notifier"
	"intel-hub/internal/store"
)

const (
	emailCodeTTL      = 10 * time.Minute
	emailCodeCooldown = 60 * time.Second
)

// SetMailer overrides the transactional email sender (used in tests or custom mailers).
func (s *Server) SetMailer(m notifier.Mailer) {
	s.mailer = m
}

func (s *Server) mailEnabled() bool {
	return s.mailer != nil && s.mailer.Enabled()
}

type authContextKey struct{}

type authPrincipal struct {
	UserID   int64
	Username string
	IsLegacy bool
	RawToken string
}

type ipRateBucket struct {
	fails       int
	lockedUntil time.Time
	windowStart time.Time
}

type authRateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*ipRateBucket
}

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{buckets: make(map[string]*ipRateBucket)}
}

func (l *authRateLimiter) allow(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweepLocked(now)
	b, ok := l.buckets[ip]
	if !ok {
		return true, 0
	}
	if now.Before(b.lockedUntil) {
		return false, time.Until(b.lockedUntil)
	}
	if now.Sub(b.windowStart) > 15*time.Minute {
		delete(l.buckets, ip)
	}
	return true, 0
}

func (l *authRateLimiter) sweepLocked(now time.Time) {
	if len(l.buckets) <= 1024 {
		return
	}
	for ip, b := range l.buckets {
		if now.After(b.lockedUntil) && (b.windowStart.IsZero() || now.Sub(b.windowStart) > 15*time.Minute) {
			delete(l.buckets, ip)
		}
	}
	for len(l.buckets) > 1024 {
		var oldestIP string
		var oldest time.Time
		for ip, b := range l.buckets {
			if oldestIP == "" || b.windowStart.Before(oldest) {
				oldestIP = ip
				oldest = b.windowStart
			}
		}
		if oldestIP == "" {
			break
		}
		delete(l.buckets, oldestIP)
	}
}

func (l *authRateLimiter) recordFail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweepLocked(now)
	b, ok := l.buckets[ip]
	if !ok || now.Sub(b.windowStart) > 15*time.Minute {
		b = &ipRateBucket{windowStart: now}
		l.buckets[ip] = b
	}
	b.fails++
	if b.fails >= 5 {
		b.lockedUntil = now.Add(15 * time.Minute)
	}
}

func (l *authRateLimiter) reset(ip string) {
	l.mu.Lock()
	delete(l.buckets, ip)
	l.mu.Unlock()
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func isLoopbackRemote(r *http.Request) bool {
	ip := net.ParseIP(remoteHost(r))
	return ip != nil && ip.IsLoopback()
}

func clientIP(r *http.Request) string {
	if isLoopbackRemote(r) {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
			return cf
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first, _, ok := strings.Cut(xff, ","); ok {
				return strings.TrimSpace(first)
			}
			return xff
		}
	}
	if host := remoteHost(r); host != "" {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) authMasterSecret(ctx context.Context) (string, error) {
	return s.store.EnsureAuthMasterSecret(ctx, strings.TrimSpace(s.cfg.Server.APIToken))
}

func principalFromContext(ctx context.Context) (authPrincipal, bool) {
	p, ok := ctx.Value(authContextKey{}).(authPrincipal)
	return p, ok
}

// handleAuthStatus is public so the login UI can show "首次创建账号" vs "账号登录" cleanly.
func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	n, _ := s.store.CountUsers(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"has_users":           n > 0,
		"requires_setup":      n == 0,
		"setup_key_needed":    strings.TrimSpace(s.cfg.Server.APIToken) != "",
		"email_reset_enabled": s.mailEnabled(),
	})
}

func (s *Server) handleAuthRegister(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if ok, wait := s.authLimiter.allow(ip); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试",
		})
		return
	}

	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		SetupKey    string `json:"setup_key"`
		DeviceName  string `json:"device_name"`
		Platform    string `json:"platform"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的请求格式"})
		return
	}

	// Require server setup key (INTEL_API_TOKEN). If the key is unset but accounts already exist, refuse open registration.
	expectedKey := strings.TrimSpace(s.cfg.Server.APIToken)
	if expectedKey != "" {
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.SetupKey)), []byte(expectedKey)) != 1 {
			s.authLimiter.recordFail(ip)
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "服务器授权密钥（Setup Key / API Token）校验失败"})
			return
		}
	} else {
		n, err := s.store.CountUsers(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法校验注册状态"})
			return
		}
		if n > 0 {
			s.authLimiter.recordFail(ip)
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "未配置 INTEL_API_TOKEN，已有账号时禁止无密钥注册"})
			return
		}
	}

	user, err := s.store.CreateUserWithEmail(r.Context(), req.Username, req.DisplayName, req.Email, req.Password)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	tok, exp, err := s.store.CreateSession(r.Context(), user.ID, req.DeviceName, req.Platform)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "创建登录会话失败"})
		return
	}
	s.authLimiter.reset(ip)
	log.Printf("[auth] registered account username=%s platform=%s", user.Username, req.Platform)

	writeJSON(w, http.StatusOK, map[string]any{
		"token":       tok,
		"expires_at":  exp,
		"user":        user,
		"preferences": map[string]any{},
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if ok, wait := s.authLimiter.allow(ip); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "登录失败次数过多，请 " + wait.Round(time.Second).String() + " 后再试",
		})
		return
	}

	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		DeviceName string `json:"device_name"`
		Platform   string `json:"platform"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的请求格式"})
		return
	}

	user, err := s.store.GetUserByLogin(r.Context(), req.Username)
	hashToVerify := store.DummyPasswordHash
	if err == nil && user != nil {
		hashToVerify = user.PasswordHash
	}
	passwordOK := store.VerifyPassword(req.Password, hashToVerify)
	if err != nil || user == nil || !passwordOK {
		s.authLimiter.recordFail(ip)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "用户名或密码错误"})
		return
	}

	tok, exp, err := s.store.CreateSession(r.Context(), user.ID, req.DeviceName, req.Platform)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "创建登录会话失败"})
		return
	}
	s.authLimiter.reset(ip)

	prefs := s.decryptUserPrefsMap(r.Context(), user)
	log.Printf("[auth] login success username=%s platform=%s", user.Username, req.Platform)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":       tok,
		"expires_at":  exp,
		"user":        user,
		"preferences": prefs,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFromContext(r.Context())
	if ok && !p.IsLegacy && p.RawToken != "" {
		_ = s.store.RevokeSessionToken(r.Context(), p.RawToken)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.IsLegacy {
		writeJSON(w, http.StatusOK, map[string]any{
			"legacy_token_mode": true,
			"user":              nil,
			"preferences":       map[string]any{},
		})
		return
	}
	user, err := s.store.GetUserByID(r.Context(), p.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "账号不存在或会话已失效"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"legacy_token_mode":   false,
		"user":                user,
		"email_reset_enabled": s.mailEnabled(),
		"preferences":         s.decryptUserPrefsMap(r.Context(), user),
	})
}

func (s *Server) handleUpdatePreferences(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.IsLegacy {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "请使用账号登录后再同步云端加密配置"})
		return
	}
	var prefs map[string]any
	if err := json.NewDecoder(r.Body).Decode(&prefs); err != nil || prefs == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json preferences"})
		return
	}
	user, err := s.store.GetUserByID(r.Context(), p.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "账号不存在"})
		return
	}
	master, err := s.authMasterSecret(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "密钥初始化失败"})
		return
	}
	rawJSON, _ := json.Marshal(prefs)
	enc, err := store.EncryptUserPrefs(master, user.EncSalt, string(rawJSON))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "配置加密失败"})
		return
	}
	if err := s.store.UpdateUserPreferencesEnc(r.Context(), user.ID, enc); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "保存云端加密配置失败"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "encrypted": true, "preferences": prefs})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.IsLegacy {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "请先登录个人账号"})
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	user, err := s.store.GetUserByID(r.Context(), p.UserID)
	if err != nil || !store.VerifyPassword(req.OldPassword, user.PasswordHash) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "原密码不正确"})
		return
	}
	if err := s.store.UpdateUserPassword(r.Context(), user.ID, req.NewPassword); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	_ = s.store.RevokeOtherSessions(r.Context(), user.ID, p.RawToken)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSendBindEmailCode(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.IsLegacy {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "请先登录个人账号"})
		return
	}
	if !s.mailEnabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "服务端尚未配置邮件服务（RESEND_API_KEY），暂时无法发送验证码"})
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	normEmail, err := store.NormalizeEmail(req.Email)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if existing, err := s.store.GetUserByEmail(r.Context(), normEmail); err == nil && existing != nil && existing.ID != p.UserID {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "该邮箱已被其他账号绑定"})
		return
	}

	code, wait, err := s.store.CreateVerificationCode(r.Context(), p.UserID, normEmail, "bind_email", emailCodeTTL, emailCodeCooldown)
	if errors.Is(err, store.ErrCodeCooldown) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "发送过于频繁，请 " + wait.Round(time.Second).String() + " 后再试",
		})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "生成验证码失败"})
		return
	}

	sendCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.mailer.SendCode(sendCtx, normEmail, "bind_email", code, int(emailCodeTTL/time.Minute)); err != nil {
		s.store.InvalidateVerificationCodes(r.Context(), p.UserID, "bind_email")
		log.Printf("[auth] send bind_email code failed user=%s: %v", p.Username, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "验证码发送失败，请稍后重试或检查邮件服务配置"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"masked_email": store.MaskEmail(normEmail),
		"message":      "验证码已发送至 " + store.MaskEmail(normEmail) + "，10 分钟内有效",
	})
}

func (s *Server) handleConfirmBindEmail(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFromContext(r.Context())
	if !ok || p.IsLegacy {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "请先登录个人账号"})
		return
	}
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	normEmail, err := store.NormalizeEmail(req.Email)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.store.VerifyAndConsumeCode(r.Context(), p.UserID, normEmail, "bind_email", req.Code); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "验证码无效、已过期或尝试次数过多"})
		return
	}
	if _, err := s.store.UpdateUserEmail(r.Context(), p.UserID, normEmail, true); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	user, _ := s.store.GetUserByID(r.Context(), p.UserID)
	log.Printf("[auth] bound verified email user=%s email=%s", p.Username, store.MaskEmail(normEmail))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"user":    user,
		"message": "安全邮箱已绑定并验证",
	})
}

func (s *Server) handlePasswordResetRequest(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if ok, wait := s.authLimiter.allow(ip); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试",
		})
		return
	}
	if !s.mailEnabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "服务端尚未配置邮件服务（RESEND_API_KEY），请联系管理员处理"})
		return
	}
	var req struct {
		Identifier string `json:"identifier"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的请求格式"})
		return
	}
	ident := strings.TrimSpace(req.Identifier)
	if ident == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请输入用户名或绑定邮箱"})
		return
	}

	const neutralMsg = "如果该账号已绑定安全邮箱，6 位重置验证码已发送，请查收邮件（10 分钟内有效）"
	user, err := s.store.GetUserByLogin(r.Context(), ident)
	if err != nil || user == nil || strings.TrimSpace(user.Email) == "" {
		// Anti-enumeration: do not reveal whether the username/email exists.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": neutralMsg})
		return
	}

	code, wait, err := s.store.CreateVerificationCode(r.Context(), user.ID, user.Email, "reset_password", emailCodeTTL, emailCodeCooldown)
	if errors.Is(err, store.ErrCodeCooldown) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "验证码发送过于频繁，请 " + wait.Round(time.Second).String() + " 后再试",
		})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "生成重置验证码失败"})
		return
	}

	sendCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.mailer.SendCode(sendCtx, user.Email, "reset_password", code, int(emailCodeTTL/time.Minute)); err != nil {
		s.store.InvalidateVerificationCodes(r.Context(), user.ID, "reset_password")
		log.Printf("[auth] send reset_password code failed user=%s: %v", user.Username, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "重置邮件发送失败，请稍后重试"})
		return
	}
	log.Printf("[auth] password reset code dispatched user=%s to=%s", user.Username, store.MaskEmail(user.Email))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": neutralMsg})
}

func (s *Server) handlePasswordResetConfirm(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if ok, wait := s.authLimiter.allow(ip); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试",
		})
		return
	}
	var req struct {
		Identifier  string `json:"identifier"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的请求格式"})
		return
	}
	ident := strings.TrimSpace(req.Identifier)
	if ident == "" || strings.TrimSpace(req.Code) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请填写账号/邮箱与 6 位验证码"})
		return
	}
	if len(req.NewPassword) < 8 || len(req.NewPassword) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "新密码长度需在 8~128 位之间"})
		return
	}

	user, err := s.store.GetUserByLogin(r.Context(), ident)
	if err != nil || user == nil || strings.TrimSpace(user.Email) == "" {
		s.authLimiter.recordFail(ip)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "验证码无效、已过期或账号信息不匹配"})
		return
	}
	if err := s.store.VerifyAndConsumeCode(r.Context(), user.ID, user.Email, "reset_password", req.Code); err != nil {
		s.authLimiter.recordFail(ip)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "验证码无效、已过期或尝试次数过多"})
		return
	}
	if err := s.store.UpdateUserPassword(r.Context(), user.ID, req.NewPassword); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !user.EmailVerified {
		_, _ = s.store.UpdateUserEmail(r.Context(), user.ID, user.Email, true)
	}
	// Revoke all existing sessions across devices after password reset.
	_ = s.store.RevokeOtherSessions(r.Context(), user.ID, "")
	s.authLimiter.reset(ip)
	log.Printf("[auth] password reset completed user=%s", user.Username)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "密码已重置，请使用新密码重新登录",
	})
}

func (s *Server) decryptUserPrefsMap(ctx context.Context, user *store.UserAccount) map[string]any {
	out := map[string]any{}
	if user == nil || strings.TrimSpace(user.PreferencesEnc) == "" {
		return out
	}
	master, err := s.authMasterSecret(ctx)
	if err != nil {
		return out
	}
	plain, err := store.DecryptUserPrefs(master, user.EncSalt, user.PreferencesEnc)
	if err != nil {
		return out
	}
	_ = json.Unmarshal([]byte(plain), &out)
	return out
}
