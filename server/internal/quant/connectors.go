package quant

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/market"
	"intel-hub/internal/store"
)

const (
	settingKeyConnectorsEnc  = "quant_connectors_enc"
	settingKeyConnectorsSalt = "quant_connectors_salt"
)

// ConnectorConfig stores full credentials for one execution sidecar (encrypted at rest via AES-256-GCM).
type ConnectorConfig struct {
	Broker      string `json:"broker"` // futu | freqtrade | qmt
	Enabled     bool   `json:"enabled"`
	BaseURL     string `json:"base_url"`
	BearerToken string `json:"bearer_token,omitempty"`
	Username    string `json:"username,omitempty"`
	Password    string `json:"password,omitempty"`
	OpenDHost   string `json:"opend_host,omitempty"`
	OpenDPort   int    `json:"opend_port,omitempty"`
	TrdEnv      string `json:"trd_env,omitempty"` // SIMULATE | REAL | PAPER
	UpdatedAt   int64  `json:"updated_at"`
}

// ConnectorSummary is the redacted representation safe to return to the client UI.
type ConnectorSummary struct {
	Broker      string `json:"broker"`
	Enabled     bool   `json:"enabled"`
	Configured  bool   `json:"configured"`
	BaseURL     string `json:"base_url"`
	HasToken    bool   `json:"has_token"`
	TokenMask   string `json:"token_mask,omitempty"`
	Username    string `json:"username,omitempty"`
	HasPassword bool   `json:"has_password"`
	OpenDHost   string `json:"opend_host,omitempty"`
	OpenDPort   int    `json:"opend_port,omitempty"`
	TrdEnv      string `json:"trd_env"`
	Online          bool   `json:"online"`
	StatusText      string `json:"status_text"`
	OpenDConnected  bool   `json:"opend_connected"`
	CaptchaRequired bool   `json:"captcha_required"`
	LV1HK           bool   `json:"lv1_hk"`
	LV1US           bool   `json:"lv1_us"`
	QuotaUsed       int    `json:"quota_used,omitempty"`
	QuotaMax    int    `json:"quota_max,omitempty"`
	LastTickAt  int64  `json:"last_tick_at,omitempty"`
	UpdatedAt   int64  `json:"updated_at"`
}

// ConnectorUpdateRequest updates one connector while optionally preserving existing secrets.
type ConnectorUpdateRequest struct {
	Enabled     bool   `json:"enabled"`
	BaseURL     string `json:"base_url"`
	BearerToken string `json:"bearer_token"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	OpenDHost   string `json:"opend_host"`
	OpenDPort   int    `json:"opend_port"`
	TrdEnv      string `json:"trd_env"`
	ClearSecret bool   `json:"clear_secret"`
}

// ConnectorTestResult returns live diagnostic probe results for a connector.
type ConnectorTestResult struct {
	Broker    string `json:"broker"`
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	TrdEnv    string `json:"trd_env,omitempty"`
	DryRun          bool   `json:"dry_run"`
	Connected       bool   `json:"connected"`
	OpenDConnected  bool   `json:"opend_connected"`
	CaptchaRequired bool   `json:"captcha_required"`
	LV1HK           bool   `json:"lv1_hk"`
	LV1US           bool   `json:"lv1_us"`
	QuotaUsed       int    `json:"quota_used,omitempty"`
	QuotaMax  int    `json:"quota_max,omitempty"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ConnectorManager manages encrypted connector credentials in SQLite and hot-reloads
// Gateway broker adapters & Freqtrade sidecar settings without server restarts.
type ConnectorManager struct {
	st         *store.Store
	gw         *Gateway
	svc        *Service
	secretHint string
	client     *http.Client

	mu              sync.RWMutex
	configs         map[string]ConnectorConfig
	symbolsProvider ExtraSymbolsProvider
	subCooldown     map[string]time.Time
	subSem          chan struct{}
}

// SetSymbolsProvider attaches a callback returning active watched symbols for Futu auto-subscription.
func (m *ConnectorManager) SetSymbolsProvider(fn ExtraSymbolsProvider) {
	m.mu.Lock()
	m.symbolsProvider = fn
	m.mu.Unlock()
}

func (m *ConnectorManager) futuAdapter() *HTTPBrokerAdapter {
	if m.gw == nil {
		return nil
	}
	m.gw.mu.RLock()
	ad := m.gw.adapters["futu"]
	m.gw.mu.RUnlock()
	if h, ok := ad.(*HTTPBrokerAdapter); ok {
		return h
	}
	return nil
}

// SyncFutuSubscriptions pushes all active HK/US symbols to the broker-futu sidecar /subscribe endpoint.
func (m *ConnectorManager) SyncFutuSubscriptions(ctx context.Context, extra []string) (map[string]any, error) {
	ad := m.futuAdapter()
	if ad == nil {
		return nil, fmt.Errorf("富途侧车通道未启用或未注册")
	}
	var pool []string
	if len(extra) > 0 {
		pool = MergeSymbolUniverse(extra)
	} else {
		m.mu.RLock()
		fn := m.symbolsProvider
		m.mu.RUnlock()
		var dynamic []string
		if fn != nil {
			dynamic = fn(ctx)
		}
		pool = MergeSymbolUniverse(dynamic)
	}
	hkUs := make([]string, 0, len(pool))
	for _, s := range pool {
		if strings.HasPrefix(s, "HK:") || strings.HasPrefix(s, "US:") {
			hkUs = append(hkUs, s)
		}
	}
	if len(hkUs) == 0 {
		return map[string]any{"subscribed": []string{}, "quota_used": 0, "quota_max": 300}, nil
	}
	res, err := ad.Subscribe(ctx, hkUs, false)
	if err != nil {
		return nil, err
	}
	quotaUsed := 0
	quotaMax := 300
	if qm, ok := res["quota"].(map[string]any); ok {
		if u, ok := qm["total_used"].(float64); ok {
			quotaUsed = int(u)
		} else if p, ok := qm["pinned"].(float64); ok {
			d, _ := qm["dynamic"].(float64)
			c, _ := qm["cooldown"].(float64)
			quotaUsed = int(p + d + c)
		}
		if tl, ok := qm["total_limit"].(float64); ok && tl > 0 {
			quotaMax = int(tl)
		} else if mx, ok := qm["max_total"].(float64); ok && mx > 0 {
			quotaMax = int(mx)
		}
	}
	return map[string]any{
		"subscribed": hkUs,
		"quota_used": quotaUsed,
		"quota_max":  quotaMax,
		"raw":        res,
	}, nil
}

// SubscribeFutuSymbolAsync asks the online Futu sidecar to subscribe a single HK/US symbol
// with per-symbol 5m cooldown and bounded concurrency so chart browsing cannot exhaust quota.
func (m *ConnectorManager) SubscribeFutuSymbolAsync(canonSym string) {
	if m == nil || (!strings.HasPrefix(canonSym, "HK:") && !strings.HasPrefix(canonSym, "US:")) {
		return
	}
	ad := m.futuAdapter()
	if ad == nil {
		return
	}
	now := time.Now()
	m.mu.Lock()
	if m.subCooldown == nil {
		m.subCooldown = make(map[string]time.Time)
	}
	if m.subSem == nil {
		m.subSem = make(chan struct{}, 4)
	}
	if exp, ok := m.subCooldown[canonSym]; ok && now.Before(exp) {
		m.mu.Unlock()
		return
	}
	if len(m.subCooldown) >= 512 {
		for k, exp := range m.subCooldown {
			if !now.Before(exp) {
				delete(m.subCooldown, k)
			}
		}
		if len(m.subCooldown) >= 512 {
			m.mu.Unlock()
			return
		}
	}
	m.subCooldown[canonSym] = now.Add(5 * time.Minute)
	sem := m.subSem
	m.mu.Unlock()

	select {
	case sem <- struct{}{}:
		go func() {
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = ad.Subscribe(ctx, []string{canonSym}, false)
		}()
	default:
		// Drop excess burst; cooldown prevents hammering the sidecar.
	}
}

func NewConnectorManager(st *store.Store, gw *Gateway, svc *Service, secretHint string) *ConnectorManager {
	return &ConnectorManager{
		st:          st,
		gw:          gw,
		svc:         svc,
		secretHint:  strings.TrimSpace(secretHint),
		client:      &http.Client{Timeout: 6 * time.Second},
		configs:     defaultConnectorConfigsFromEnv(),
		subCooldown: make(map[string]time.Time),
		subSem:      make(chan struct{}, 4),
	}
}

func supportedBroker(raw string) (string, error) {
	b := strings.ToLower(strings.TrimSpace(raw))
	switch b {
	case "futu", "freqtrade", "qmt":
		return b, nil
	default:
		return "", fmt.Errorf("unsupported broker %q (want futu|freqtrade|qmt)", raw)
	}
}

func defaultConnectorConfigsFromEnv() map[string]ConnectorConfig {
	futuURL := strings.TrimRight(strings.TrimSpace(os.Getenv("BROKER_FUTU_URL")), "/")
	futuEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("BROKER_FUTU_ENABLED")), "true") && futuURL != ""
	qmtURL := strings.TrimRight(strings.TrimSpace(os.Getenv("BROKER_QMT_URL")), "/")
	qmtEnabled := strings.EqualFold(strings.TrimSpace(os.Getenv("BROKER_QMT_ENABLED")), "true") && qmtURL != ""
	ftURL := strings.TrimRight(strings.TrimSpace(os.Getenv("QUANT_FREQTRADE_URL")), "/")
	ftEnabled := ftURL != ""
	return map[string]ConnectorConfig{
		"futu": {
			Broker:      "futu",
			Enabled:     futuEnabled,
			BaseURL:     futuURL,
			BearerToken: strings.TrimSpace(os.Getenv("BROKER_FUTU_TOKEN")),
			OpenDHost:   "127.0.0.1",
			OpenDPort:   11111,
			TrdEnv:      "SIMULATE",
		},
		"freqtrade": {
			Broker:   "freqtrade",
			Enabled:  ftEnabled,
			BaseURL:  ftURL,
			Username: strings.TrimSpace(os.Getenv("QUANT_FREQTRADE_USER")),
			Password: strings.TrimSpace(os.Getenv("QUANT_FREQTRADE_PASS")),
			TrdEnv:   "PAPER",
		},
		"qmt": {
			Broker:      "qmt",
			Enabled:     qmtEnabled,
			BaseURL:     qmtURL,
			BearerToken: strings.TrimSpace(os.Getenv("BROKER_QMT_TOKEN")),
			TrdEnv:      "SIMULATE",
		},
	}
}

func validateSidecarURL(raw string) (string, error) {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return "", fmt.Errorf("sidecar url is required when enabled")
	}
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", fmt.Errorf("invalid sidecar url %q (must start with http:// or https://)", raw)
	}
	return u, nil
}

func maskSecret(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) <= 4 {
		return "****"
	}
	return trimmed[:2] + "****" + trimmed[len(trimmed)-2:]
}

func (m *ConnectorManager) ensureSalt(ctx context.Context) (string, error) {
	if m.st == nil {
		return "", fmt.Errorf("store unavailable")
	}
	if existing, err := m.st.GetSetting(ctx, settingKeyConnectorsSalt); err == nil && strings.TrimSpace(existing) != "" {
		return strings.TrimSpace(existing), nil
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	salt := base64.StdEncoding.EncodeToString(buf)
	if err := m.st.SetSetting(ctx, settingKeyConnectorsSalt, salt); err != nil {
		return "", err
	}
	return salt, nil
}

func (m *ConnectorManager) persistLocked(ctx context.Context) error {
	if m.st == nil || m.st.IsReadOnly() {
		return nil
	}
	master, err := m.st.EnsureAuthMasterSecret(ctx, m.secretHint)
	if err != nil {
		return err
	}
	salt, err := m.ensureSalt(ctx)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(m.configs)
	if err != nil {
		return err
	}
	enc, err := store.EncryptUserPrefs(master, salt, string(plain))
	if err != nil {
		return err
	}
	return m.st.SetSetting(ctx, settingKeyConnectorsEnc, enc)
}

func (m *ConnectorManager) applyLocked(cfg ConnectorConfig) {
	switch cfg.Broker {
	case "futu", "qmt":
		if m.gw == nil {
			return
		}
		if cfg.Enabled && strings.TrimSpace(cfg.BaseURL) != "" {
			m.gw.RegisterAdapter(cfg.Broker, NewHTTPBrokerAdapter(cfg.Broker, cfg.BaseURL, cfg.BearerToken))
			if cfg.Broker == "qmt" && m.gw.ledger != nil {
				_ = m.gw.ledger.EnsureQMTAccount(context.Background())
			}
		} else {
			m.gw.UnregisterAdapter(cfg.Broker)
		}
	case "freqtrade":
		if m.svc == nil {
			return
		}
		if cfg.Enabled && strings.TrimSpace(cfg.BaseURL) != "" {
			m.svc.ConfigureSidecar(cfg.BaseURL, cfg.Username, cfg.Password)
			if m.gw != nil {
				m.gw.RegisterAdapter("freqtrade", NewFreqtradeBrokerAdapter(m.svc))
			}
		} else {
			m.svc.ConfigureSidecar("", "", "")
			if m.gw != nil {
				m.gw.UnregisterAdapter("freqtrade")
			}
		}
	}
}

// LoadAndApply decrypts persisted connector configs from SQLite (falling back to env defaults)
// and registers active adapters on Gateway / Service.
func (m *ConnectorManager) LoadAndApply(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st != nil {
		enc, err := m.st.GetSetting(ctx, settingKeyConnectorsEnc)
		salt, serr := m.st.GetSetting(ctx, settingKeyConnectorsSalt)
		if err == nil && serr == nil && strings.TrimSpace(enc) != "" && strings.TrimSpace(salt) != "" {
			if master, merr := m.st.EnsureAuthMasterSecret(ctx, m.secretHint); merr == nil {
				if plain, derr := store.DecryptUserPrefs(master, salt, enc); derr == nil {
					var loaded map[string]ConnectorConfig
					if json.Unmarshal([]byte(plain), &loaded) == nil {
						for k, v := range loaded {
							if bk, berr := supportedBroker(k); berr == nil {
								v.Broker = bk
								m.configs[bk] = v
							}
						}
					}
				} else {
					log.Printf("[connectors] decrypt warning (falling back to env defaults): %v", derr)
				}
			}
		}
	}
	for _, cfg := range m.configs {
		m.applyLocked(cfg)
	}
}

// SaveAndApply validates, encrypts, persists, and hot-reloads one connector config immediately.
func (m *ConnectorManager) SaveAndApply(ctx context.Context, rawBroker string, req ConnectorUpdateRequest) (ConnectorSummary, error) {
	broker, err := supportedBroker(rawBroker)
	if err != nil {
		return ConnectorSummary{}, err
	}
	m.mu.Lock()
	cur := m.configs[broker]
	cur.Broker = broker
	cur.Enabled = req.Enabled

	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if req.Enabled {
		validURL, uerr := validateSidecarURL(baseURL)
		if uerr != nil {
			m.mu.Unlock()
			return ConnectorSummary{}, uerr
		}
		cur.BaseURL = validURL
	} else {
		cur.BaseURL = baseURL
	}

	if req.ClearSecret {
		cur.BearerToken = ""
		cur.Password = ""
	} else {
		if strings.TrimSpace(req.BearerToken) != "" {
			cur.BearerToken = strings.TrimSpace(req.BearerToken)
		}
		if strings.TrimSpace(req.Password) != "" {
			cur.Password = strings.TrimSpace(req.Password)
		}
	}
	cur.Username = strings.TrimSpace(req.Username)
	if broker == "futu" {
		if strings.TrimSpace(req.OpenDHost) != "" {
			cur.OpenDHost = strings.TrimSpace(req.OpenDHost)
		} else if cur.OpenDHost == "" {
			cur.OpenDHost = "127.0.0.1"
		}
		if req.OpenDPort > 0 && req.OpenDPort <= 65535 {
			cur.OpenDPort = req.OpenDPort
		} else if cur.OpenDPort == 0 {
			cur.OpenDPort = 11111
		}
	}
	env := strings.ToUpper(strings.TrimSpace(req.TrdEnv))
	switch broker {
	case "freqtrade":
		if env != "REAL" {
			env = "PAPER"
		}
	default:
		if env != "REAL" {
			env = "SIMULATE"
		}
	}
	cur.TrdEnv = env
	cur.UpdatedAt = time.Now().Unix()

	m.configs[broker] = cur
	if err := m.persistLocked(ctx); err != nil {
		m.mu.Unlock()
		return ConnectorSummary{}, err
	}
	m.applyLocked(cur)
	m.mu.Unlock()

	if broker == "futu" && cur.Enabled && strings.TrimSpace(cur.BaseURL) != "" {
		go func() {
			sctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			if _, serr := m.SyncFutuSubscriptions(sctx, nil); serr != nil {
				log.Printf("[quant-connectors] auto-sync futu subscriptions failed: %v", serr)
			}
		}()
	}

	return m.buildSummary(ctx, cur), nil
}

func (m *ConnectorManager) effectiveConfig(broker string, override *ConnectorUpdateRequest) ConnectorConfig {
	m.mu.RLock()
	cfg := m.configs[broker]
	m.mu.RUnlock()
	cfg.Broker = broker
	if override == nil {
		return cfg
	}
	if strings.TrimSpace(override.BaseURL) != "" {
		cfg.BaseURL = strings.TrimRight(strings.TrimSpace(override.BaseURL), "/")
	}
	if strings.TrimSpace(override.BearerToken) != "" {
		cfg.BearerToken = strings.TrimSpace(override.BearerToken)
	}
	if strings.TrimSpace(override.Username) != "" {
		cfg.Username = strings.TrimSpace(override.Username)
	}
	if strings.TrimSpace(override.Password) != "" {
		cfg.Password = strings.TrimSpace(override.Password)
	}
	return cfg
}

// TestConnector probes live connectivity, TrdEnv, and quota metrics for a connector.
func (m *ConnectorManager) TestConnector(ctx context.Context, rawBroker string, override *ConnectorUpdateRequest) (ConnectorTestResult, error) {
	broker, err := supportedBroker(rawBroker)
	if err != nil {
		return ConnectorTestResult{}, err
	}
	cfg := m.effectiveConfig(broker, override)
	res := ConnectorTestResult{Broker: broker, DryRun: true, TrdEnv: cfg.TrdEnv}
	validURL, uerr := validateSidecarURL(cfg.BaseURL)
	if uerr != nil {
		res.Error = uerr.Error()
		return res, nil
	}
	start := time.Now()
	if broker == "freqtrade" {
		pingErr := m.probeFreqtrade(ctx, validURL, cfg.Username, cfg.Password, &res)
		res.LatencyMS = time.Since(start).Milliseconds()
		if pingErr != nil {
			res.Error = pingErr.Error()
			return res, nil
		}
		res.OK = true
		res.Connected = true
		if res.Message == "" {
			res.Message = "Freqtrade 连接正常"
		}
		return res, nil
	}

	probeErr := m.probeSidecar(ctx, validURL, cfg.BearerToken, &res)
	res.LatencyMS = time.Since(start).Milliseconds()
	if probeErr != nil {
		res.Error = probeErr.Error()
		return res, nil
	}
	res.OK = true
	res.Connected = true
	if res.Message == "" {
		res.Message = fmt.Sprintf("%s 侧车连通正常 (%s)", strings.ToUpper(broker), res.TrdEnv)
	}
	return res, nil
}

func (m *ConnectorManager) probeSidecar(ctx context.Context, baseURL, token string, out *ConnectorTestResult) error {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, baseURL+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("health HTTP %d", resp.StatusCode)
	}
	var h FutuHealthStatus
	if err := json.Unmarshal(raw, &h); err != nil {
		return fmt.Errorf("invalid health json: %w", err)
	}
	if h.TrdEnv.TrdEnv != "" {
		out.TrdEnv = strings.ToUpper(h.TrdEnv.TrdEnv)
	}
	out.DryRun = h.TrdEnv.DryRun || out.TrdEnv != "REAL"
	out.OpenDConnected = h.TrdEnv.OpenDConnected || h.TrdEnv.Connected
	out.CaptchaRequired = h.TrdEnv.CaptchaRequired
	out.LV1HK = h.TrdEnv.LV1HK
	out.LV1US = h.TrdEnv.LV1US
	out.QuotaUsed = h.Quota.TotalUsed
	if out.QuotaUsed == 0 {
		out.QuotaUsed = h.Quota.Used
	}
	if out.QuotaUsed == 0 {
		out.QuotaUsed = h.Quota.Pinned + h.Quota.Dynamic + h.Quota.Cooldown
	}
	out.QuotaMax = h.Quota.TotalLimit
	if out.QuotaMax <= 0 {
		out.QuotaMax = h.Quota.MaxTotal
	}
	if out.QuotaMax <= 0 {
		out.QuotaMax = h.Quota.Max
	}

	if h.TrdEnv.CaptchaRequired {
		return fmt.Errorf("侧车需要完成登录验证码校验")
	}
	if !h.OK {
		if h.TrdEnv.Enabled && !out.OpenDConnected {
			return fmt.Errorf("OpenD 网关未连通")
		}
		return fmt.Errorf("侧车健康检查返回未就绪 (ok=false)")
	}
	if h.TrdEnv.Enabled && !out.OpenDConnected {
		return fmt.Errorf("OpenD 网关未连通")
	}

	// Also verify bearer token against /trd-env if token provided.
	if strings.TrimSpace(token) != "" {
		treq, _ := http.NewRequestWithContext(cctx, http.MethodGet, baseURL+"/trd-env", nil)
		treq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
		tresp, terr := m.client.Do(treq)
		if terr != nil {
			return fmt.Errorf("trd-env check failed: %w", terr)
		}
		tresp.Body.Close()
		if tresp.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("Bearer Token 鉴权失败 (HTTP 401)")
		}
		if tresp.StatusCode >= 300 {
			return fmt.Errorf("trd-env HTTP %d", tresp.StatusCode)
		}
	}
	return nil
}

func (m *ConnectorManager) probeFreqtrade(ctx context.Context, baseURL, user, pass string, out *ConnectorTestResult) error {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, baseURL+"/api/v1/show_config", nil)
	if err != nil {
		return err
	}
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("Freqtrade 用户名或密码错误 (HTTP 401)")
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("Freqtrade HTTP %d", resp.StatusCode)
	}
	var cfg struct {
		DryRun   bool   `json:"dry_run"`
		State    string `json:"state"`
		Exchange string `json:"exchange"`
	}
	_ = json.Unmarshal(raw, &cfg)
	out.DryRun = cfg.DryRun
	if cfg.DryRun {
		out.TrdEnv = "PAPER"
	} else {
		out.TrdEnv = "REAL"
	}
	out.Message = fmt.Sprintf("Freqtrade 在线 (%s · %s · %s)", strings.ToUpper(cfg.Exchange), cfg.State, out.TrdEnv)
	return nil
}

func (m *ConnectorManager) buildSummary(ctx context.Context, cfg ConnectorConfig) ConnectorSummary {
	sum := ConnectorSummary{
		Broker:      cfg.Broker,
		Enabled:     cfg.Enabled,
		Configured:  strings.TrimSpace(cfg.BaseURL) != "",
		BaseURL:     cfg.BaseURL,
		HasToken:    strings.TrimSpace(cfg.BearerToken) != "",
		TokenMask:   maskSecret(cfg.BearerToken),
		Username:    cfg.Username,
		HasPassword: strings.TrimSpace(cfg.Password) != "",
		OpenDHost:   cfg.OpenDHost,
		OpenDPort:   cfg.OpenDPort,
		TrdEnv:      cfg.TrdEnv,
		StatusText:  "未启用",
		UpdatedAt:   cfg.UpdatedAt,
	}
	if cfg.Broker == "qmt" && m.gw != nil && m.gw.freshness != nil {
		cnFresh := m.gw.freshness.Evaluate(market.MarketCN)
		sum.LastTickAt = cnFresh.LastTickAt
	}
	if !cfg.Enabled || !sum.Configured {
		return sum
	}
	testRes, _ := m.TestConnector(ctx, cfg.Broker, nil)
	sum.Online = testRes.OK
	sum.OpenDConnected = testRes.OpenDConnected
	sum.CaptchaRequired = testRes.CaptchaRequired
	sum.LV1HK = testRes.LV1HK
	sum.LV1US = testRes.LV1US
	sum.QuotaUsed = testRes.QuotaUsed
	sum.QuotaMax = testRes.QuotaMax
	if testRes.TrdEnv != "" {
		sum.TrdEnv = testRes.TrdEnv
	}
	if testRes.OK {
		sum.StatusText = "在线"
	} else if testRes.Error != "" {
		sum.StatusText = "离线: " + testRes.Error
	} else {
		sum.StatusText = "离线"
	}
	return sum
}

// ListSummaries returns redacted connector configs and live reachability status for all three brokers.
func (m *ConnectorManager) ListSummaries(ctx context.Context) []ConnectorSummary {
	order := []string{"futu", "freqtrade", "qmt"}
	m.mu.RLock()
	snaps := make([]ConnectorConfig, 0, len(order))
	for _, b := range order {
		cfg := m.configs[b]
		cfg.Broker = b
		snaps = append(snaps, cfg)
	}
	m.mu.RUnlock()
	out := make([]ConnectorSummary, 0, len(snaps))
	for _, cfg := range snaps {
		out = append(out, m.buildSummary(ctx, cfg))
	}
	return out
}
