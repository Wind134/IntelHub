package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/notifier"
	"intel-hub/internal/store"
)

const (
	emailCodeTTL         = 10 * time.Minute
	emailCodeCooldown    = 60 * time.Second
	emailHourlyLimit     = 5
	emailHourlyWindow    = time.Hour
	rateLimitMaxBuckets  = 1024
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

func normalizeRateLimitKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "acct:") {
		return s
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		addr = addr.Unmap()
		if addr.Is6() {
			return netip.PrefixFrom(addr, 64).Masked().String()
		}
		return addr.String()
	}
	return s
}

func accountRateKey(ident string) string {
	s := strings.ToLower(strings.TrimSpace(ident))
	if s == "" {
		return ""
	}
	return "acct:" + s
}

func (l *authRateLimiter) allow(rawKey string) (bool, time.Duration) {
	key := normalizeRateLimitKey(rawKey)
	if key == "" {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweepLocked(now)
	b, ok := l.buckets[key]
	if !ok {
		return true, 0
	}
	if now.Before(b.lockedUntil) {
		return false, time.Until(b.lockedUntil)
	}
	if now.Sub(b.windowStart) > 15*time.Minute {
		delete(l.buckets, key)
	}
	return true, 0
}

func (l *authRateLimiter) allowKeys(keys ...string) (bool, time.Duration) {
	var maxWait time.Duration
	for _, k := range keys {
		if k == "" {
			continue
		}
		if ok, wait := l.allow(k); !ok && wait > maxWait {
			maxWait = wait
		}
	}
	if maxWait > 0 {
		return false, maxWait
	}
	return true, 0
}

func (l *authRateLimiter) sweepLocked(now time.Time) {
	if len(l.buckets) <= rateLimitMaxBuckets {
		return
	}
	for k, b := range l.buckets {
		if !now.Before(b.lockedUntil) && (b.windowStart.IsZero() || now.Sub(b.windowStart) > 15*time.Minute) {
			delete(l.buckets, k)
		}
	}
	for len(l.buckets) > rateLimitMaxBuckets {
		var oldestKey string
		var oldest time.Time
		for k, b := range l.buckets {
			// Never evict an active lockout bucket (prevents memory-flood lockout bypass).
			if now.Before(b.lockedUntil) {
				continue
			}
			if oldestKey == "" || b.windowStart.Before(oldest) {
				oldestKey = k
				oldest = b.windowStart
			}
		}
		if oldestKey == "" {
			break
		}
		delete(l.buckets, oldestKey)
	}
}

func (l *authRateLimiter) recordFail(rawKey string) {
	key := normalizeRateLimitKey(rawKey)
	if key == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweepLocked(now)
	b, ok := l.buckets[key]
	if !ok || now.Sub(b.windowStart) > 15*time.Minute {
		b = &ipRateBucket{windowStart: now}
		l.buckets[key] = b
	}
	b.fails++
	if b.fails >= 5 {
		b.lockedUntil = now.Add(15 * time.Minute)
	}
}

func (l *authRateLimiter) recordFailKeys(keys ...string) {
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		nk := normalizeRateLimitKey(k)
		if nk == "" {
			continue
		}
		if _, dup := seen[nk]; dup {
			continue
		}
		seen[nk] = struct{}{}
		l.recordFail(nk)
	}
}

func (l *authRateLimiter) reset(rawKey string) {
	key := normalizeRateLimitKey(rawKey)
	if key == "" {
		return
	}
	l.mu.Lock()
	delete(l.buckets, key)
	l.mu.Unlock()
}

func (l *authRateLimiter) resetKeys(keys ...string) {
	for _, k := range keys {
		if k != "" {
			l.reset(k)
		}
	}
}

type emailQuotaBucket struct {
	timestamps []time.Time
}

type emailRateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*emailQuotaBucket
	limit   int
	window  time.Duration
}

func newEmailRateLimiter(limit int, window time.Duration) *emailRateLimiter {
	return &emailRateLimiter{
		buckets: make(map[string]*emailQuotaBucket),
		limit:   limit,
		window:  window,
	}
}

func (e *emailRateLimiter) pruneLocked(b *emailQuotaBucket, cutoff time.Time) {
	n := 0
	for _, ts := range b.timestamps {
		if ts.After(cutoff) {
			b.timestamps[n] = ts
			n++
		}
	}
	b.timestamps = b.timestamps[:n]
}

func (e *emailRateLimiter) sweepLocked(now time.Time) {
	if len(e.buckets) <= rateLimitMaxBuckets {
		return
	}
	cutoff := now.Add(-e.window)
	for k, b := range e.buckets {
		e.pruneLocked(b, cutoff)
		if len(b.timestamps) == 0 {
			delete(e.buckets, k)
		}
	}
}

func (e *emailRateLimiter) allow(key string) bool {
	if key == "" {
		return true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	b, ok := e.buckets[key]
	if !ok {
		return true
	}
	e.pruneLocked(b, now.Add(-e.window))
	if len(b.timestamps) == 0 {
		delete(e.buckets, key)
		return true
	}
	return len(b.timestamps) < e.limit
}

func (e *emailRateLimiter) record(key string) {
	if key == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	e.sweepLocked(now)
	b, ok := e.buckets[key]
	if !ok {
		b = &emailQuotaBucket{}
		e.buckets[key] = b
	}
	e.pruneLocked(b, now.Add(-e.window))
	b.timestamps = append(b.timestamps, now)
}

func (e *emailRateLimiter) allowAndRecord(keys ...string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-e.window)
	e.sweepLocked(now)
	for _, k := range keys {
		if k == "" {
			continue
		}
		if b, ok := e.buckets[k]; ok {
			e.pruneLocked(b, cutoff)
			if len(b.timestamps) >= e.limit {
				return false
			}
		}
	}
	for _, k := range keys {
		if k == "" {
			continue
		}
		b, ok := e.buckets[k]
		if !ok {
			b = &emailQuotaBucket{}
			e.buckets[k] = b
		}
		b.timestamps = append(b.timestamps, now)
	}
	return true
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
			// Take rightmost non-empty hop appended by the trusted proxy, not client-spoofed leftmost hops.
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				if hop := strings.TrimSpace(parts[i]); hop != "" {
					return hop
				}
			}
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

	// Require server setup key (INTEL_API_TOKEN). If the key is unset, atomically allow only the first account.
	expectedKey := strings.TrimSpace(s.cfg.Server.APIToken)
	var (
		user *store.UserAccount
		err  error
	)
	if expectedKey != "" {
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.SetupKey)), []byte(expectedKey)) != 1 {
			s.authLimiter.recordFail(ip)
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "服务器授权密钥（Setup Key / API Token）校验失败"})
			return
		}
		user, err = s.store.CreateUserWithEmail(r.Context(), req.Username, req.DisplayName, req.Email, req.Password)
	} else {
		user, err = s.store.CreateInitialUserWithEmail(r.Context(), req.Username, req.DisplayName, req.Email, req.Password)
		if errors.Is(err, store.ErrInitialSetupComplete) {
			s.authLimiter.recordFail(ip)
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
	}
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

	acctKey := accountRateKey(req.Username)
	if ok, wait := s.authLimiter.allowKeys(ip, acctKey); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "登录失败次数过多，请 " + wait.Round(time.Second).String() + " 后再试",
		})
		return
	}

	user, err := s.store.GetUserByLogin(r.Context(), req.Username)
	hashToVerify := store.DummyPasswordHash
	userAcctKey := ""
	if err == nil && user != nil {
		hashToVerify = user.PasswordHash
		userAcctKey = accountRateKey(user.Username)
		if userAcctKey != "" && userAcctKey != acctKey {
			if ok, wait := s.authLimiter.allow(userAcctKey); !ok {
				writeJSON(w, http.StatusTooManyRequests, map[string]string{
					"error": "登录失败次数过多，请 " + wait.Round(time.Second).String() + " 后再试",
				})
				return
			}
		}
	}
	passwordOK := store.VerifyPasswordContext(r.Context(), req.Password, hashToVerify)
	if err != nil || user == nil || !passwordOK {
		s.authLimiter.recordFailKeys(ip, acctKey, userAcctKey)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "用户名或密码错误"})
		return
	}

	tok, exp, err := s.store.CreateSession(r.Context(), user.ID, req.DeviceName, req.Platform)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "创建登录会话失败"})
		return
	}
	s.authLimiter.resetKeys(ip, acctKey, userAcctKey)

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
		if p.UserID > 0 {
			s.streamTickets.RevokeSession(p.UserID, p.RawToken)
			if s.hub != nil {
				s.hub.DisconnectSession(p.UserID, p.RawToken)
			}
		}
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
	ip := clientIP(r)
	acctKey := accountRateKey(p.Username)
	if ok, wait := s.authLimiter.allowKeys(ip, acctKey); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试",
		})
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
	hashToVerify := store.DummyPasswordHash
	if err == nil && user != nil {
		hashToVerify = user.PasswordHash
	}
	if err != nil || user == nil || !store.VerifyPasswordContext(r.Context(), req.OldPassword, hashToVerify) {
		s.authLimiter.recordFailKeys(ip, acctKey)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "原密码不正确"})
		return
	}
	if err := s.store.UpdateUserPassword(r.Context(), user.ID, req.NewPassword); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.authLimiter.resetKeys(ip, acctKey)
	_ = s.store.RevokeOtherSessions(r.Context(), user.ID, p.RawToken)
	s.streamTickets.RevokeOtherSessions(user.ID, p.RawToken)
	if s.hub != nil {
		s.hub.DisconnectOtherSessions(user.ID, p.RawToken)
	}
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

	master, err := s.authMasterSecret(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "密钥初始化失败"})
		return
	}

	code, wait, err := s.store.CreateVerificationCode(r.Context(), p.UserID, normEmail, "bind_email", master, emailCodeTTL, emailCodeCooldown)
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
	if !s.emailLimiter.allowAndRecord("bind_ip:"+normalizeRateLimitKey(clientIP(r)), "bind_uid:"+strconv.FormatInt(p.UserID, 10)) {
		s.store.InvalidateVerificationCodes(r.Context(), p.UserID, "bind_email")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "每小时邮件发送已达上限，请稍后再试"})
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
	master, err := s.authMasterSecret(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "密钥初始化失败"})
		return
	}
	if err := s.store.VerifyAndConsumeCode(r.Context(), p.UserID, normEmail, "bind_email", req.Code, master); err != nil {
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
	// Hourly quota check before user lookup prevents Resend exhaustion without leaking account existence.
	if !s.emailLimiter.allowAndRecord("reset_ip:"+normalizeRateLimitKey(ip), "reset_id:"+strings.ToLower(ident)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "重置邮件请求过于频繁，请 1 小时后再试",
		})
		return
	}

	user, err := s.store.GetUserByLogin(r.Context(), ident)
	if err != nil || user == nil || strings.TrimSpace(user.Email) == "" {
		// Anti-enumeration: do not reveal whether the username/email exists.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": neutralMsg})
		return
	}

	uidQuotaKey := "reset_uid:" + strconv.FormatInt(user.ID, 10)
	if !s.emailLimiter.allow(uidQuotaKey) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": neutralMsg})
		return
	}

	master, err := s.authMasterSecret(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "密钥初始化失败"})
		return
	}

	code, _, err := s.store.CreateVerificationCode(r.Context(), user.ID, user.Email, "reset_password", master, emailCodeTTL, emailCodeCooldown)
	if errors.Is(err, store.ErrCodeCooldown) {
		// Anti-enumeration: return identical 200 OK neutral response on cooldown instead of 429.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": neutralMsg})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "生成重置验证码失败"})
		return
	}
	s.emailLimiter.record(uidQuotaKey)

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
	acctKey := accountRateKey(ident)
	if ok, wait := s.authLimiter.allowKeys(ip, acctKey); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试",
		})
		return
	}
	if len(req.NewPassword) < 8 || len(req.NewPassword) > 128 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "新密码长度需在 8~128 位之间"})
		return
	}

	user, err := s.store.GetUserByLogin(r.Context(), ident)
	if err != nil || user == nil || strings.TrimSpace(user.Email) == "" {
		s.authLimiter.recordFailKeys(ip, acctKey)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "验证码无效、已过期或账号信息不匹配"})
		return
	}
	userAcctKey := accountRateKey(user.Username)
	if userAcctKey != "" && userAcctKey != acctKey {
		if ok, wait := s.authLimiter.allow(userAcctKey); !ok {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{
				"error": "尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试",
			})
			return
		}
	}
	master, err := s.authMasterSecret(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "密钥初始化失败"})
		return
	}
	if err := s.store.VerifyAndConsumeCode(r.Context(), user.ID, user.Email, "reset_password", req.Code, master); err != nil {
		s.authLimiter.recordFailKeys(ip, acctKey, userAcctKey)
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
	// Revoke all existing sessions, stream tickets, and active WebSockets across devices after password reset.
	_ = s.store.RevokeOtherSessions(r.Context(), user.ID, "")
	s.streamTickets.RevokeUser(user.ID)
	if s.hub != nil {
		s.hub.DisconnectUser(user.ID)
	}
	s.authLimiter.resetKeys(ip, acctKey, userAcctKey)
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
