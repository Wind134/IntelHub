package capital

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/ha"
	"intel-hub/internal/store"
)

//go:embed all:webdist
var embeddedWebFS embed.FS

const sessionCookieName = "infohub_capital_sid"

// WebServer 提供独立端口（默认 127.0.0.1:8788）的三地资金流向 Web 看板与严格鉴权 API。
type WebServer struct {
	cfg     *config.Config
	store   *store.Store
	engine  *Engine
	limiter *loginLimiter
}

type loginRateBucket struct {
	fails       int
	windowStart time.Time
	lockedUntil time.Time
}

type loginLimiter struct {
	mu      sync.Mutex
	buckets map[string]*loginRateBucket
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{buckets: make(map[string]*loginRateBucket)}
}

func normalizeCapitalRateKey(raw string) string {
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

func capitalAccountKey(ident string) string {
	s := strings.ToLower(strings.TrimSpace(ident))
	if s == "" {
		return ""
	}
	return "acct:" + s
}

func (l *loginLimiter) allow(rawKey string) (bool, time.Duration) {
	key := normalizeCapitalRateKey(rawKey)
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

func (l *loginLimiter) allowKeys(keys ...string) (bool, time.Duration) {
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

func (l *loginLimiter) sweepLocked(now time.Time) {
	if len(l.buckets) <= 1024 {
		return
	}
	for k, b := range l.buckets {
		if !now.Before(b.lockedUntil) && (b.windowStart.IsZero() || now.Sub(b.windowStart) > 15*time.Minute) {
			delete(l.buckets, k)
		}
	}
	for len(l.buckets) > 1024 {
		var oldestKey string
		var oldest time.Time
		for k, b := range l.buckets {
			// Never evict an active lockout bucket.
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

func (l *loginLimiter) fail(rawKey string) {
	key := normalizeCapitalRateKey(rawKey)
	if key == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweepLocked(now)
	b, ok := l.buckets[key]
	if !ok || now.Sub(b.windowStart) > 15*time.Minute {
		b = &loginRateBucket{windowStart: now}
		l.buckets[key] = b
	}
	b.fails++
	if b.fails >= 5 {
		b.lockedUntil = now.Add(15 * time.Minute)
	}
}

func (l *loginLimiter) failKeys(keys ...string) {
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		nk := normalizeCapitalRateKey(k)
		if nk == "" {
			continue
		}
		if _, dup := seen[nk]; dup {
			continue
		}
		seen[nk] = struct{}{}
		l.fail(nk)
	}
}

func (l *loginLimiter) reset(rawKey string) {
	key := normalizeCapitalRateKey(rawKey)
	if key == "" {
		return
	}
	l.mu.Lock()
	delete(l.buckets, key)
	l.mu.Unlock()
}

func (l *loginLimiter) resetKeys(keys ...string) {
	for _, k := range keys {
		if k != "" {
			l.reset(k)
		}
	}
}

func NewWebServer(cfg *config.Config, st *store.Store, engine *Engine) *WebServer {
	return &WebServer{
		cfg:     cfg,
		store:   st,
		engine:  engine,
		limiter: newLoginLimiter(),
	}
}

func withMaxBody(next http.Handler, n int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, n)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *WebServer) RegisterAPIRoutes(
	mux *http.ServeMux,
	prefix string,
	readWrap func(http.HandlerFunc) http.HandlerFunc,
	writeJSONWrap func(http.HandlerFunc) http.HandlerFunc,
	writeNoBodyWrap func(http.HandlerFunc) http.HandlerFunc,
) {
	p := strings.TrimRight(prefix, "/")
	mux.HandleFunc("GET "+p+"/overview", readWrap(s.handleOverview))
	mux.HandleFunc("GET "+p+"/cn/etfs", readWrap(s.handleCNETFs))
	mux.HandleFunc("GET "+p+"/cn/etfs/{code}", readWrap(s.handleCNETFDetail))
	mux.HandleFunc("GET "+p+"/us/overview", readWrap(s.handleUSOverview))
	mux.HandleFunc("GET "+p+"/us/institutions/{cik}", readWrap(s.handleUSInstitution))
	mux.HandleFunc("GET "+p+"/us/stocks/{symbol}", readWrap(s.handleUSStock))
	mux.HandleFunc("GET "+p+"/hk/southbound", readWrap(s.handleHKSouthbound))
	mux.HandleFunc("GET "+p+"/hk/stocks/{code}", readWrap(s.handleHKStockDetail))
	mux.HandleFunc("GET "+p+"/crypto/overview", readWrap(s.handleCryptoOverview))
	mux.HandleFunc("GET "+p+"/crypto/{symbol}", readWrap(s.handleCryptoDetail))
	mux.HandleFunc("GET "+p+"/watchlist", readWrap(s.handleListWatchlist))
	mux.HandleFunc("POST "+p+"/watchlist", writeJSONWrap(s.handleAddWatchlist))
	mux.HandleFunc("DELETE "+p+"/watchlist/{market}/{code}", writeNoBodyWrap(s.handleDeleteWatchlist))
	mux.HandleFunc("POST "+p+"/sync", writeJSONWrap(s.handleTriggerSync))
}

func (s *WebServer) Handler() http.Handler {
	mux := http.NewServeMux()

	// 公共健康与鉴权入口
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "capital-flow-web"})
	})
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/register", s.handleRegister)
	mux.HandleFunc("POST /api/auth/logout", s.requireCSRF(false, s.handleLogout))
	mux.HandleFunc("GET /api/auth/me", s.requireAuth(s.handleMe))

	// 严格受登录态保护的三地资金流向 API（未登录一律 401 拒绝）
	s.RegisterAPIRoutes(
		mux,
		"/api/capital",
		s.requireAuth,
		func(h http.HandlerFunc) http.HandlerFunc { return s.requireCSRF(true, s.requireAuth(h)) },
		func(h http.HandlerFunc) http.HandlerFunc { return s.requireCSRF(false, s.requireAuth(h)) },
	)

	// 静态前端资源（SPA fallback，前端路由内强制未登录仅展示登录页，且所有数据接口严格 401）
	sub, err := fs.Sub(embeddedWebFS, "webdist")
	if err == nil {
		fileSrv := http.FileServer(http.FS(sub))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
				return
			}
			clean := strings.TrimPrefix(r.URL.Path, "/")
			if clean == "" {
				clean = "index.html"
			}
			if f, err := sub.Open(clean); err == nil {
				stat, serr := f.Stat()
				f.Close()
				if serr == nil && !stat.IsDir() {
					fileSrv.ServeHTTP(w, r)
					return
				}
			}
			// SPA History fallback
			idx, err := fs.ReadFile(sub, "index.html")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(idx)
		})
	}
	return withCapitalSecurityHeaders(withMaxBody(ha.WithStandbyReadOnlyMiddleware(s.cfg, s.store.IsReadOnly(), mux), 1<<20))
}

func withCapitalSecurityHeaders(next http.Handler) http.Handler {
	const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if isHTTPSRequest(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *WebServer) requireCSRF(requireJSONBody bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host == "" || !strings.EqualFold(u.Host, r.Host) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "CSRF origin mismatch"})
				return
			}
		}
		if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs == "cross-site" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "CSRF cross-site request blocked"})
			return
		}
		ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
		hasFetchHeader := strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Requested-With")), "fetch")
		if requireJSONBody {
			if ct != "application/json" && !hasFetchHeader {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "CSRF content-type check failed"})
				return
			}
		} else if (ct == "application/x-www-form-urlencoded" || ct == "multipart/form-data" || ct == "text/plain") && !hasFetchHeader {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "CSRF form submission blocked"})
			return
		}
		next(w, r)
	}
}

type sessCtxKey struct{}

func (s *WebServer) extractToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		return strings.TrimSpace(c.Value)
	}
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

func (s *WebServer) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := s.extractToken(r)
		if tok == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "请先登录后访问"})
			return
		}
		sess, err := s.store.ValidateSessionToken(r.Context(), tok)
		if err != nil || sess == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "登录会话已失效，请重新登录"})
			return
		}
		ctx := context.WithValue(r.Context(), sessCtxKey{}, sess)
		next(w, r.WithContext(ctx))
	}
}

func (s *WebServer) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	n, _ := s.store.CountUsers(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"has_users":        n > 0,
		"requires_setup":   n == 0,
		"setup_key_needed": strings.TrimSpace(s.cfg.Server.APIToken) != "",
	})
}

func (s *WebServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := reqIP(r)
	if ok, wait := s.limiter.allow(ip); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "登录尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试"})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	acctKey := capitalAccountKey(req.Username)
	if ok, wait := s.limiter.allowKeys(ip, acctKey); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "登录尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试"})
		return
	}
	user, err := s.store.GetUserByLogin(r.Context(), req.Username)
	hashToVerify := store.DummyPasswordHash
	userAcctKey := ""
	if err == nil && user != nil {
		hashToVerify = user.PasswordHash
		userAcctKey = capitalAccountKey(user.Username)
		if userAcctKey != "" && userAcctKey != acctKey {
			if ok, wait := s.limiter.allow(userAcctKey); !ok {
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "登录尝试过于频繁，请 " + wait.Round(time.Second).String() + " 后再试"})
				return
			}
		}
	}
	passwordOK := store.VerifyPasswordContext(r.Context(), req.Password, hashToVerify)
	if err != nil || user == nil || !passwordOK {
		s.limiter.failKeys(ip, acctKey, userAcctKey)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "用户名或密码错误"})
		return
	}
	tok, exp, err := s.store.CreateSession(r.Context(), user.ID, "Capital Flow Web", "web")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "创建会话失败"})
		return
	}
	s.limiter.resetKeys(ip, acctKey, userAcctKey)
	setSessionCookie(w, r, tok, exp)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": user})
}

func (s *WebServer) handleRegister(w http.ResponseWriter, r *http.Request) {
	ip := reqIP(r)
	if ok, wait := s.limiter.allow(ip); !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "操作过于频繁，请 " + wait.Round(time.Second).String() + " 后再试"})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		SetupKey string `json:"setup_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求"})
		return
	}
	expected := strings.TrimSpace(s.cfg.Server.APIToken)
	var (
		user *store.UserAccount
		err  error
	)
	if expected != "" {
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.SetupKey)), []byte(expected)) != 1 {
			s.limiter.fail(ip)
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "注册邀请密钥（服务器 INTEL_API_TOKEN）校验失败"})
			return
		}
		user, err = s.store.CreateUser(r.Context(), req.Username, req.Username, req.Password)
	} else {
		user, err = s.store.CreateInitialUserWithEmail(r.Context(), req.Username, req.Username, "", req.Password)
		if errors.Is(err, store.ErrInitialSetupComplete) {
			s.limiter.fail(ip)
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
			return
		}
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	tok, exp, err := s.store.CreateSession(r.Context(), user.ID, "Capital Flow Web", "web")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "创建会话失败"})
		return
	}
	s.limiter.reset(ip)
	setSessionCookie(w, r, tok, exp)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": user})
}

func (s *WebServer) handleLogout(w http.ResponseWriter, r *http.Request) {
	if tok := s.extractToken(r); tok != "" {
		_ = s.store.RevokeSessionToken(r.Context(), tok)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *WebServer) handleMe(w http.ResponseWriter, r *http.Request) {
	sess := r.Context().Value(sessCtxKey{}).(*store.UserSession)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"user": map[string]any{
			"id":       sess.UserID,
			"username": sess.Username,
		},
	})
}

func (s *WebServer) handleOverview(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	statuses, _ := s.engine.Repo.ListSyncStatuses(r.Context())
	cnList, _ := s.engine.Repo.ListCNETFSummaries(r.Context())
	usFilings, _ := s.engine.Repo.ListLatestUSFilings(r.Context())
	hkSB, hkDate, _ := s.engine.Repo.ListLatestHKSouthbound(r.Context(), 50)

	cnGovTotalYi := 0.0
	cnFlow1DYi := 0.0
	cnSurgeCount := 0
	for _, e := range cnList {
		cnGovTotalYi += e.GovMTMValueYi
		cnFlow1DYi += e.Flow1DYi
		if e.VolumeSignal == "intraday_surge" || e.VolumeSignal == "confirmed_inflow" {
			cnSurgeCount++
		}
	}
	usTotalUSD := 0.0
	for _, f := range usFilings {
		usTotalUSD += f.TotalValueUSD
	}
	hkNet1DYi := 0.0
	for _, h := range hkSB {
		hkNet1DYi += h.NetFlowHKDYi
	}

	cryptoSnaps, _ := s.engine.Repo.ListCryptoSnapshots(r.Context())
	cryptoTotalOI := 0.0
	cryptoFundingSum := 0.0
	for _, c := range cryptoSnaps {
		cryptoTotalOI += c.TotalOIUSD
		cryptoFundingSum += c.OKXFundingAnnual
	}
	cryptoAvgFunding := 0.0
	if len(cryptoSnaps) > 0 {
		cryptoAvgFunding = cryptoFundingSum / float64(len(cryptoSnaps))
	}
	var cryptoStable CryptoStablecoinOverview
	if rawStable, err := s.engine.Repo.LoadCryptoStablecoins(r.Context()); err == nil && rawStable != "" {
		_ = json.Unmarshal([]byte(rawStable), &cryptoStable)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"statuses":        statuses,
		"progress":        s.engine.SnapshotProgress(),
		"tushare_enabled": s.engine.CN.ts.Enabled(),
		"kpi": map[string]any{
			"cn_gov_total_rmb_yi":        cnGovTotalYi,
			"cn_flow_1d_rmb_yi":          cnFlow1DYi,
			"cn_surge_count":             cnSurgeCount,
			"cn_etf_count":               len(cnList),
			"us_inst_count":              len(usFilings),
			"us_total_aum_usd":           usTotalUSD,
			"hk_latest_date":             hkDate,
			"hk_top50_flow_hkd":          hkNet1DYi,
			"crypto_total_oi_usd":        cryptoTotalOI,
			"crypto_stablecoin_mcap_usd": cryptoStable.TotalMcapUSD,
			"crypto_avg_funding_annual":  cryptoAvgFunding,
			"crypto_count":               len(cryptoSnaps),
		},
	})
}

func (s *WebServer) handleCNETFs(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	items, err := s.engine.Repo.ListCNETFSummaries(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	trend, _ := s.engine.Repo.GetCNFlowTrend(r.Context(), 90)
	writeJSON(w, http.StatusOK, map[string]any{
		"currency": "RMB",
		"items":    items,
		"trend":    trend,
	})
}

func (s *WebServer) handleCNETFDetail(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	code := strings.TrimSpace(r.PathValue("code"))
	series, err := s.engine.Repo.GetCNETFSeries(r.Context(), code, 90)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	holders, _ := s.engine.Repo.GetCNETFHolders(r.Context(), code)
	writeJSON(w, http.StatusOK, map[string]any{
		"code":     code,
		"currency": "RMB",
		"series":   series,
		"holders":  holders,
	})
}

func (s *WebServer) handleUSOverview(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	filings, _ := s.engine.Repo.ListLatestUSFilings(r.Context())
	consensus, _ := s.engine.Repo.ListUSConsensusStocks(r.Context(), 80)
	writeJSON(w, http.StatusOK, map[string]any{
		"currency":     "USD",
		"institutions": filings,
		"consensus":    consensus,
	})
}

func (s *WebServer) handleUSInstitution(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	cik := padCIK(r.PathValue("cik"))
	reportDate := strings.TrimSpace(r.URL.Query().Get("report_date"))
	assetClass := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("asset_class")))
	if assetClass == "" {
		assetClass = "EQUITY"
	}
	holdings, dates, err := s.engine.Repo.ListUSInstitutionHoldings(r.Context(), cik, reportDate, assetClass)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cik":          cik,
		"currency":     "USD",
		"report_dates": dates,
		"holdings":     holdings,
	})
}

func (s *WebServer) handleUSStock(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	sym := strings.TrimSpace(r.PathValue("symbol"))
	items, err := s.engine.Repo.ListUSStockByInstitutions(r.Context(), sym)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"symbol":   strings.ToUpper(sym),
		"currency": "USD",
		"holdings": items,
	})
}

func (s *WebServer) handleHKSouthbound(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	items, latestDate, err := s.engine.Repo.ListLatestHKSouthbound(r.Context(), 120)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	watches, _ := s.engine.Repo.ListWatchlist(r.Context(), "hk_stock")
	writeJSON(w, http.StatusOK, map[string]any{
		"currency":        "HKD",
		"settlement_date": latestDate,
		"trade_date":      SettlementToTradeDate(latestDate),
		"items":           items,
		"ccass_watchlist": watches,
	})
}

func (s *WebServer) handleHKStockDetail(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	code := padHKCode(r.PathValue("code"))
	sb, snaps, brokers, err := s.engine.Repo.GetHKStockDetail(r.Context(), code)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"code":            code,
		"currency":        "HKD",
		"southbound":      sb,
		"ccass_snapshots": snaps,
		"top_brokers":     brokers,
	})
}

func (s *WebServer) handleCryptoOverview(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	items, err := s.engine.Repo.ListCryptoSnapshots(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if items == nil {
		items = []CryptoMarketSnapshot{}
	}
	var stable CryptoStablecoinOverview
	if rawStable, err := s.engine.Repo.LoadCryptoStablecoins(r.Context()); err == nil && rawStable != "" {
		_ = json.Unmarshal([]byte(rawStable), &stable)
	}
	trend, _ := s.engine.Repo.ListCryptoHistory(r.Context(), "ALL", 48)
	if trend == nil {
		trend = []CryptoHistoryPoint{}
	}
	asOf := ""
	if len(items) > 0 && items[0].UpdatedAt > 0 {
		asOf = time.Unix(items[0].UpdatedAt, 0).In(shanghaiTZ).Format("2006-01-02 15:04")
	}
	writeJSON(w, http.StatusOK, CryptoOverviewPayload{
		Currency:    "USD",
		AsOf:        asOf,
		Stablecoins: stable,
		Items:       items,
		Trend:       trend,
	})
}

func (s *WebServer) handleCryptoDetail(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	sym := NormalizeCryptoSymbol(r.PathValue("symbol"))
	if sym == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid crypto symbol"})
		return
	}
	snap, err := s.engine.Repo.GetCryptoSnapshot(r.Context(), sym)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if snap == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "symbol not found"})
		return
	}
	hist, err := s.engine.Repo.ListCryptoHistory(r.Context(), sym, 72)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if hist == nil {
		hist = []CryptoHistoryPoint{}
	}
	writeJSON(w, http.StatusOK, CryptoSymbolDetailPayload{
		Item:    *snap,
		History: hist,
	})
}

func (s *WebServer) handleListWatchlist(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	market := strings.TrimSpace(r.URL.Query().Get("market"))
	items, err := s.engine.Repo.ListWatchlist(r.Context(), market)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *WebServer) handleAddWatchlist(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	var item WatchItem
	if err := json.NewDecoder(r.Body).Decode(&item); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效请求体"})
		return
	}
	if err := s.engine.Repo.UpsertWatchItem(r.Context(), item); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *WebServer) handleDeleteWatchlist(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	market := strings.TrimSpace(r.PathValue("market"))
	code := strings.TrimSpace(r.PathValue("code"))
	if err := s.engine.Repo.DeleteWatchItem(r.Context(), market, code); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *WebServer) handleTriggerSync(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil || s.engine.Repo == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "capital engine unavailable"})
		return
	}
	var req struct {
		Market string `json:"market"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Market == "" {
		req.Market = "all"
	}
	// 只排队一次并交给 TriggerSyncAsync 去 runMarkets。
	// 若先 MarkSyncQueued 再异步 TriggerSync，第二次排队会因 Running=true 被跳过，
	// 既不进入采集，也不走 finishProgress，cn_etf 会卡住并导致后续官方场次被跳过。
	_ = s.engine.TriggerSyncAsync(req.Market)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":       true,
		"started":  req.Market,
		"progress": s.engine.SnapshotProgress(),
	})
}

func isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return isLoopbackRemote(r) && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, tok string, expUnix int64) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		Expires:  time.Unix(expUnix, 0),
		HttpOnly: true,
		Secure:   isHTTPSRequest(r),
		SameSite: http.SameSiteStrictMode,
	})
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

func reqIP(r *http.Request) string {
	if isLoopbackRemote(r) {
		if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
			return cf
		}
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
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

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
