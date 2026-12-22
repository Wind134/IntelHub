package config

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server     ServerConfig     `yaml:"server"`
	Budget     BudgetConfig     `yaml:"budget"`
	LLM        LLMConfig        `yaml:"llm"`
	Search     SearchConfig     `yaml:"search"`
	TwitterAPI TwitterAPIConfig `yaml:"twitter_api"`
	Finnhub    FinnhubConfig    `yaml:"finnhub"`
	Filters    FilterConfig     `yaml:"filters"`
	Notify     NotifyConfig     `yaml:"notify"`
	Mail       MailConfig       `yaml:"mail"`
	Feeds      []FeedConfig     `yaml:"feeds"`
	HA         HAConfig         `yaml:"ha"`
	Edge       EdgeConfig       `yaml:"edge"`
}

// EdgeConfig configures the lightweight regional edge-worker daemon.
type EdgeConfig struct {
	HubURL       string `yaml:"hub_url"`
	APIToken     string `yaml:"api_token"`
	StateDBPath  string `yaml:"state_db_path"`
	EnableCNETF  *bool  `yaml:"enable_cn_etf"`
	EnableFeeds  *bool  `yaml:"enable_feeds"`
	HeartbeatSec int    `yaml:"heartbeat_sec"`
}

// IsCNETFEnabled reports whether the edge-worker should collect CN ETF capital data (defaults to true).
func (c EdgeConfig) IsCNETFEnabled() bool {
	return c.EnableCNETF == nil || *c.EnableCNETF
}

// IsFeedsEnabled reports whether the edge-worker should collect regional feeds (defaults to true).
func (c EdgeConfig) IsFeedsEnabled() bool {
	return c.EnableFeeds == nil || *c.EnableFeeds
}

func applyEdgeDefaults(cfg *Config) {
	if cfg.Edge.EnableCNETF == nil {
		cfg.Edge.EnableCNETF = boolPtr(true)
	}
	if cfg.Edge.EnableFeeds == nil {
		cfg.Edge.EnableFeeds = boolPtr(true)
	}
	if strings.TrimSpace(cfg.Edge.StateDBPath) == "" {
		cfg.Edge.StateDBPath = "~/.hermes/intel/edge_worker.db"
	}
	if cfg.Edge.HeartbeatSec <= 0 {
		cfg.Edge.HeartbeatSec = 120
	}
	if strings.TrimSpace(cfg.Edge.APIToken) == "" {
		cfg.Edge.APIToken = strings.TrimSpace(cfg.Server.APIToken)
	}
}

type MailConfig struct {
	ResendAPIKey string `yaml:"resend_api_key"`
	ResendURL    string `yaml:"resend_url"`
	From         string `yaml:"from"`
}

type HAConfig struct {
	Enabled              bool                `yaml:"enabled"`
	Role                 string              `yaml:"role"`
	NodeID               string              `yaml:"node_id"`
	ProbeListenAddr      string              `yaml:"probe_listen_addr"`
	PrimaryPublicURL     string              `yaml:"primary_public_url"`
	PrimaryWGURL         string              `yaml:"primary_wg_url"`
	ProbeIntervalSec     int                 `yaml:"probe_interval_sec"`
	ProbeTimeoutSec      int                 `yaml:"probe_timeout_sec"`
	FailThreshold        int                 `yaml:"fail_threshold"`
	PrimarySSHHost       string              `yaml:"primary_ssh_host"`
	PrimarySSHUser       string              `yaml:"primary_ssh_user"`
	PrimarySSHPort       int                 `yaml:"primary_ssh_port"`
	PrimaryServiceName   string              `yaml:"primary_service_name"`
	PrimaryLitestreamSvc string              `yaml:"primary_litestream_svc"`
	StandbyServiceName   string              `yaml:"standby_service_name"`
	StandbyLitestreamDir string              `yaml:"standby_litestream_dir"`
	StandbyDBPath        string              `json:"-" yaml:"standby_db_path"`
	StandbyBackupDir     string              `yaml:"standby_backup_dir"`
	StateFile            string              `yaml:"state_file"`
	LitestreamBin        string              `yaml:"litestream_bin"`
	SyncRemoteHost       string              `yaml:"sync_remote_host"`
	SyncRemoteUser       string              `yaml:"sync_remote_user"`
	SyncRemotePort       int                 `yaml:"sync_remote_port"`
	SyncRemoteBin        string              `yaml:"sync_remote_bin"`
	SyncRemoteOut        string              `yaml:"sync_remote_out"`
	Cloudflare           CloudflareDNSConfig `yaml:"cloudflare"`
}

type CloudflareDNSConfig struct {
	APIToken      string   `yaml:"api_token"`
	ZoneID        string   `yaml:"zone_id"`
	RecordNames   []string `yaml:"record_names"`
	PrimaryTarget string   `yaml:"primary_target"`
	StandbyTarget string   `yaml:"standby_target"`
	Proxied       *bool    `yaml:"proxied"`
	TTL           int      `yaml:"ttl"`
}

// NormalizedRole returns "standby" or "primary" (default).
func (c *Config) NormalizedRole() string {
	if strings.EqualFold(strings.TrimSpace(c.HA.Role), "standby") {
		return "standby"
	}
	return "primary"
}

// IsStandby reports whether the node is configured in read-only standby role.
func (c *Config) IsStandby() bool {
	return c.NormalizedRole() == "standby"
}

// EffectiveNodeID returns a non-empty identifier for health responses and alerts.
func (c *Config) EffectiveNodeID() string {
	if id := strings.TrimSpace(c.HA.NodeID); id != "" {
		return id
	}
	return c.NormalizedRole()
}

// NormalizedRegion returns the explicit lowercase region code (e.g. cn, us, jp, sg, hk, eu) or "auto".
func (c *Config) NormalizedRegion() string {
	r := strings.ToLower(strings.TrimSpace(c.Server.Region))
	if r == "" {
		return "auto"
	}
	return r
}

// IsCNRegion reports whether this node is explicitly deployed in mainland China ("cn").
func (c *Config) IsCNRegion() bool {
	return c.NormalizedRegion() == "cn"
}

func applyHADefaults(cfg *Config) {
	if cfg.HA.ProbeIntervalSec <= 0 {
		cfg.HA.ProbeIntervalSec = 60
	}
	if cfg.HA.ProbeTimeoutSec <= 0 {
		cfg.HA.ProbeTimeoutSec = 5
	}
	if cfg.HA.FailThreshold <= 0 {
		cfg.HA.FailThreshold = 3
	}
	if cfg.HA.PrimarySSHPort <= 0 {
		cfg.HA.PrimarySSHPort = 22
	}
	if strings.TrimSpace(cfg.HA.PrimaryServiceName) == "" {
		cfg.HA.PrimaryServiceName = "intel-hub.service"
	}
	if strings.TrimSpace(cfg.HA.PrimaryLitestreamSvc) == "" {
		cfg.HA.PrimaryLitestreamSvc = "litestream.service"
	}
	if strings.TrimSpace(cfg.HA.StandbyServiceName) == "" {
		cfg.HA.StandbyServiceName = "intel-hub.service"
	}
	if strings.TrimSpace(cfg.HA.LitestreamBin) == "" {
		cfg.HA.LitestreamBin = "litestream"
	}
	if strings.TrimSpace(cfg.HA.StateFile) == "" {
		cfg.HA.StateFile = "~/.hermes/intel/ha_state.json"
	}
	if strings.TrimSpace(cfg.HA.StandbyDBPath) == "" {
		cfg.HA.StandbyDBPath = cfg.Server.DBPath
	}
	if strings.TrimSpace(cfg.HA.StandbyBackupDir) == "" {
		cfg.HA.StandbyBackupDir = cfg.Server.BackupDir
	}
	if cfg.HA.SyncRemotePort <= 0 {
		cfg.HA.SyncRemotePort = 22
	}
	if strings.TrimSpace(cfg.HA.SyncRemoteBin) == "" {
		cfg.HA.SyncRemoteBin = "~/.local/bin/intel-hub"
	}
	if strings.TrimSpace(cfg.HA.SyncRemoteOut) == "" {
		cfg.HA.SyncRemoteOut = "~/backups/intel-hub/intel_hub_live.db"
	}
	if cfg.HA.Cloudflare.TTL <= 0 {
		cfg.HA.Cloudflare.TTL = 1
	}
}

type ServerConfig struct {
	ListenAddr     string   `yaml:"listen_addr"`
	CapitalWebAddr string   `yaml:"capital_web_addr"`
	DBPath         string   `yaml:"db_path"`
	APIToken       string   `yaml:"api_token"`
	PublicURL      string   `yaml:"public_url"`
	Region         string   `yaml:"region"`
	AllowedOrigins []string `yaml:"allowed_origins"`
	BackupDir      string   `yaml:"backup_dir"`
	BackupRemote   string   `yaml:"backup_remote"`
	TushareToken   string   `yaml:"tushare_token"`
	SECUserAgent   string   `yaml:"sec_user_agent"`
}

type BudgetConfig struct {
	MonthlyCapUSD float64 `yaml:"monthly_cap_usd"`
	TwitterCapUSD float64 `yaml:"twitter_cap_usd"`
}

type LLMConfig struct {
	Provider      string              `yaml:"provider"`
	BaseURL       string              `yaml:"base_url"`
	APIKey        string              `yaml:"api_key"`
	FastModel     string              `yaml:"fast_model"`
	FallbackModel string              `yaml:"fallback_model"`
	StrongModel   string              `yaml:"strong_model"`
	TimeoutSec    int                 `yaml:"timeout_sec"`
	Providers     []LLMProviderPreset `yaml:"providers"`
}

type LLMProviderPreset struct {
	Name      string   `yaml:"name"`
	BaseURL   string   `yaml:"base_url"`
	APIKeyEnv string   `yaml:"api_key_env"`
	APIKey    string   `yaml:"api_key"`
	Models    []string `yaml:"models"`
}

type SearchConfig struct {
	BraveAPIKey          string   `yaml:"brave_api_key"`
	TavilyAPIKey         string   `yaml:"tavily_api_key"`
	AuthoritativeDomains []string `yaml:"authoritative_domains"`
}

// DefaultAuthoritativeDomains returns the curated whitelist of global/Chinese wire agencies,
// authoritative financial press, regulators, and tier-1 tech primary sources.
func DefaultAuthoritativeDomains() []string {
	return []string{
		// International wire agencies & major finance/geopolitics outlets
		"reuters.com", "apnews.com", "afp.com", "bloomberg.com", "wsj.com", "ft.com",
		"cnbc.com", "bbc.com", "bbc.co.uk", "nytimes.com", "washingtonpost.com", "theguardian.com",
		"axios.com", "politico.com", "barrons.com", "nikkei.com", "nhk.or.jp", "aljazeera.com",
		// Chinese official wire agencies & authoritative financial outlets
		"news.cn", "xinhuanet.com", "cctv.com", "people.com.cn", "chinanews.com.cn",
		"caixin.com", "cls.cn", "stcn.com", "yicai.com", "thepaper.cn", "21jingji.com",
		// Regulators, central banks & tier-1 tech primary sources
		"sec.gov", "federalreserve.gov", "bls.gov", "ecb.europa.eu", "nasdaqtrader.com",
		"hkexnews.hk", "cninfo.com.cn", "polymarket.com", "whitehouse.gov", "cisa.gov",
		"gov.cn", "pbc.gov.cn", "csrc.gov.cn", "openai.com", "anthropic.com", "blog.google",
		"deepmind.google", "github.com", "huggingface.co", "nvidianews.nvidia.com",
		"apple.com", "blogs.microsoft.com",
	}
}

type TwitterAPIConfig struct {
	Enabled           bool     `yaml:"enabled"`
	APIKey            string   `yaml:"api_key"`
	ActiveIntervalSec int      `yaml:"active_interval_sec"`
	QuietIntervalSec  int      `yaml:"quiet_interval_sec"`
	Accounts          []string `yaml:"accounts"`
	QueryOverride     string   `yaml:"query_override"`
}

type FinnhubConfig struct {
	Enabled           bool     `yaml:"enabled"`
	APIKey            string   `yaml:"api_key"`
	Symbols           []string `yaml:"symbols"`
	ETFSymbols        []string `yaml:"etf_symbols"`
	WindowMinutes     int      `yaml:"window_minutes"`
	StockThresholdPct float64  `yaml:"stock_threshold_pct"`
	ETFThresholdPct   float64  `yaml:"etf_threshold_pct"`
	NewsIntervalSec   int      `yaml:"news_interval_sec"`
}

type FilterConfig struct {
	ExcludeKeywords  []string            `yaml:"exclude_keywords"`
	IncludeKeywords  []string            `yaml:"include_keywords"`
	BreakingVerbs    []string            `yaml:"breaking_verbs"`
	DomainEntities   []string            `yaml:"domain_entities"`
	MinTextLength    int                 `yaml:"min_text_length"`
	SimHashThreshold int                 `yaml:"simhash_threshold"`
	CooldownMinutes  int                 `yaml:"cooldown_minutes"`
	SemanticDedup    SemanticDedupConfig `yaml:"semantic_dedup"`
}

// SemanticDedupConfig controls hybrid semantic deduplication (Embedding + FTS5/Entity RRF + gray-zone LLM judge).
type SemanticDedupConfig struct {
	Enabled             *bool   `yaml:"enabled"`
	WindowHours         int     `yaml:"window_hours"`
	MaxCandidates       int     `yaml:"max_candidates"`
	EmbeddingBaseURL    string  `yaml:"embedding_base_url"`
	EmbeddingAPIKey     string  `yaml:"embedding_api_key"`
	EmbeddingModel      string  `yaml:"embedding_model"`
	EmbeddingDimensions int     `yaml:"embedding_dimensions"`
	HighSimThreshold    float64 `yaml:"high_sim_threshold"`
	GraySimThreshold    float64 `yaml:"gray_sim_threshold"`
	LLMJudgeEnabled     *bool   `yaml:"llm_judge_enabled"`
	UpdateNotifyMode    string  `yaml:"update_notify_mode"` // major_only | silent
	RetentionDays       int     `yaml:"retention_days"`
}

func boolPtr(v bool) *bool { return &v }

// IsEnabled reports whether semantic dedup is active (defaults to true).
func (c SemanticDedupConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// IsLLMJudgeEnabled reports whether gray-zone LLM adjudication is active (defaults to true).
func (c SemanticDedupConfig) IsLLMJudgeEnabled() bool {
	return c.LLMJudgeEnabled == nil || *c.LLMJudgeEnabled
}

// NormalizedUpdateNotifyMode returns "silent", "all", or "major_only" (default).
func (c SemanticDedupConfig) NormalizedUpdateNotifyMode() string {
	switch strings.ToLower(strings.TrimSpace(c.UpdateNotifyMode)) {
	case "silent":
		return "silent"
	case "all":
		return "all"
	default:
		return "major_only"
	}
}

func applySemanticDedupDefaults(cfg *Config) {
	sd := &cfg.Filters.SemanticDedup
	if sd.Enabled == nil {
		sd.Enabled = boolPtr(true)
	}
	if sd.LLMJudgeEnabled == nil {
		sd.LLMJudgeEnabled = boolPtr(true)
	}
	if sd.WindowHours <= 0 {
		sd.WindowHours = 72
	}
	if sd.MaxCandidates <= 0 {
		sd.MaxCandidates = 800
	}
	if strings.TrimSpace(sd.EmbeddingBaseURL) == "" {
		sd.EmbeddingBaseURL = "https://opencode.ai/inference/go/openai/v1"
	}
	if strings.TrimSpace(sd.EmbeddingModel) == "" {
		sd.EmbeddingModel = "qwen3-embedding-8b"
	}
	if sd.EmbeddingDimensions <= 0 {
		sd.EmbeddingDimensions = 512
	}
	if sd.HighSimThreshold <= 0 || sd.HighSimThreshold > 1 {
		sd.HighSimThreshold = 0.88
	}
	if sd.GraySimThreshold <= 0 || sd.GraySimThreshold >= sd.HighSimThreshold {
		sd.GraySimThreshold = 0.75
		if sd.GraySimThreshold >= sd.HighSimThreshold {
			sd.GraySimThreshold = sd.HighSimThreshold - 0.12
		}
	}
	sd.UpdateNotifyMode = sd.NormalizedUpdateNotifyMode()
	if sd.RetentionDays <= 0 {
		sd.RetentionDays = 30
	}
}

type NotifyConfig struct {
	FeishuWebhook         string `yaml:"feishu_webhook"`
	FeishuSecret          string `yaml:"feishu_secret"`
	FeishuAppID           string `yaml:"feishu_app_id"`
	FeishuAppSecret       string `yaml:"feishu_app_secret"`
	FeishuChatID          string `yaml:"feishu_chat_id"`
	FeishuMinScore        int    `yaml:"feishu_min_score"`
	FCMServiceAccountPath string `yaml:"fcm_service_account_path"`
	FCMProjectID          string `yaml:"fcm_project_id"`
	WeixinP1Mirror        bool   `yaml:"weixin_p1_mirror"`
}

type FeedConfig struct {
	Name          string   `yaml:"name"`
	Label         string   `yaml:"label"`
	Type          string   `yaml:"type"` // rss | status_atom | sec_atom | wscn_lives | cls_telegraph | cisa_kev | usgs_quake | nasdaq_halt | sec_efts_8k | hkex_filings | cninfo_filings | polymarket_mover | hn_velocity | hf_models
	Tier          string   `yaml:"tier,omitempty"` // primary | secondary
	Region        string   `yaml:"region,omitempty"`
	Category      string   `yaml:"category"`
	URL           string   `yaml:"url"`
	IntervalSec   int      `yaml:"interval_sec"`
	Enabled       bool     `yaml:"enabled"`
	BypassRules   bool     `yaml:"bypass_rules"`
	TraditionalZh bool     `yaml:"traditional_zh"`
	Symbols       []string `yaml:"symbols,omitempty"`
	MinPoints     int      `yaml:"min_points,omitempty"`
	MinComments   int      `yaml:"min_comments,omitempty"`
	WindowMin     int      `yaml:"window_min,omitempty"`
	MinVolumeUSD  float64  `yaml:"min_volume_usd,omitempty"`
	MinDeltaPct   float64  `yaml:"min_delta_pct,omitempty"`
}

// IsPrimary reports whether this feed is marked as a firsthand primary source.
func (f FeedConfig) IsPrimary() bool {
	return strings.EqualFold(strings.TrimSpace(f.Tier), "primary")
}

var cnFeedHosts = []string{
	"cninfo.com.cn", "awtmt.com", "wallstreetcn.com", "36kr.com", "huxiu.com",
	"tmtpost.com", "ithome.com", "geekpark.net", "ifanr.com", "qbitai.com",
	"leiphone.com", "oschina.net", "solidot.org", "infoq.cn", "cls.cn",
}

// EffectiveRegion resolves the feed's regional affinity ("cn", explicit code, or "global").
func (f FeedConfig) EffectiveRegion() string {
	if r := strings.ToLower(strings.TrimSpace(f.Region)); r != "" {
		return r
	}
	switch strings.ToLower(strings.TrimSpace(f.Type)) {
	case "cninfo_filings", "cls_telegraph", "wscn_lives":
		return "cn"
	}
	if rawURL := strings.TrimSpace(f.URL); rawURL != "" {
		if u, err := url.Parse(rawURL); err == nil {
			host := strings.ToLower(u.Hostname())
			if host != "" {
				if strings.HasSuffix(host, ".cn") {
					return "cn"
				}
				for _, d := range cnFeedHosts {
					if host == d || strings.HasSuffix(host, "."+d) {
						return "cn"
					}
				}
			}
		}
	}
	return "global"
}

// DefaultConfig returns sensible production defaults for the primary server.
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			ListenAddr:     "127.0.0.1:8787",
			CapitalWebAddr: "127.0.0.1:8788",
			DBPath:         "~/.hermes/intel/intel_hub.db",
			BackupDir:      "~/.hermes/intel/backups",
			SECUserAgent:   "InformationHubResearch/1.0 (research@informationhub.app)",
		},
		Budget: BudgetConfig{
			MonthlyCapUSD: 2.80,
			TwitterCapUSD: 2.50,
		},
		LLM: LLMConfig{
			Provider:      "opencode-go",
			BaseURL:       "https://opencode.ai/zen/go/v1",
			FastModel:     "deepseek-v4.1-flash",
			FallbackModel: "qwen3.8-flash",
			StrongModel:   "deepseek-v4-pro",
			TimeoutSec:    25,
		},
		Search: SearchConfig{
			AuthoritativeDomains: DefaultAuthoritativeDomains(),
		},
		TwitterAPI: TwitterAPIConfig{
			Enabled:           false,
			ActiveIntervalSec: 120,
			QuietIntervalSec:  300,
		},
		Finnhub: FinnhubConfig{
			Enabled:           false,
			Symbols:           []string{"NVDA", "AAPL", "MSFT", "GOOGL", "META", "AMZN", "TSLA", "TSM", "AVGO", "AMD", "ASML", "ARM", "PLTR", "QQQ", "SPY", "SOXX"},
			ETFSymbols:        []string{"QQQ", "SPY", "SOXX", "DIA", "IWM"},
			WindowMinutes:     5,
			StockThresholdPct: 3.5,
			ETFThresholdPct:   1.5,
			NewsIntervalSec:   120,
		},
		Filters: FilterConfig{
			MinTextLength:    15,
			SimHashThreshold: 3,
			CooldownMinutes:  30,
			SemanticDedup: SemanticDedupConfig{
				Enabled:             boolPtr(true),
				WindowHours:         72,
				MaxCandidates:       800,
				EmbeddingBaseURL:    "https://opencode.ai/inference/go/openai/v1",
				EmbeddingModel:      "qwen3-embedding-8b",
				EmbeddingDimensions: 512,
				HighSimThreshold:    0.88,
				GraySimThreshold:    0.75,
				LLMJudgeEnabled:     boolPtr(true),
				UpdateNotifyMode:    "major_only",
				RetentionDays:       30,
			},
		},
		Notify: NotifyConfig{
			FeishuMinScore: 8,
		},
	}
}

// Load reads optional .env files, YAML config, and overrides secrets from environment variables.
func Load(path string, envFiles ...string) (*Config, error) {
	for _, ef := range envFiles {
		_ = loadDotEnv(expandPath(ef))
	}

	cfg := DefaultConfig()
	if path != "" {
		expanded := expandPath(path)
		data, err := os.ReadFile(expanded)
		if err != nil {
			return nil, fmt.Errorf("read config %s: %w", expanded, err)
		}
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse yaml %s: %w", expanded, err)
		}
	}

	applyEnvOverrides(cfg)
	applyHADefaults(cfg)
	applyEdgeDefaults(cfg)
	applySemanticDedupDefaults(cfg)
	cfg.Server.DBPath = expandPath(cfg.Server.DBPath)
	cfg.Server.BackupDir = expandPath(cfg.Server.BackupDir)
	cfg.Edge.StateDBPath = expandPath(cfg.Edge.StateDBPath)
	cfg.Notify.FCMServiceAccountPath = expandPath(cfg.Notify.FCMServiceAccountPath)
	cfg.HA.StandbyLitestreamDir = expandPath(cfg.HA.StandbyLitestreamDir)
	cfg.HA.StandbyDBPath = expandPath(cfg.HA.StandbyDBPath)
	cfg.HA.StandbyBackupDir = expandPath(cfg.HA.StandbyBackupDir)
	cfg.HA.StateFile = expandPath(cfg.HA.StateFile)
	if strings.Contains(cfg.HA.LitestreamBin, "/") || strings.HasPrefix(cfg.HA.LitestreamBin, "~") {
		cfg.HA.LitestreamBin = expandPath(cfg.HA.LitestreamBin)
	}

	if cfg.Budget.MonthlyCapUSD <= 0 {
		cfg.Budget.MonthlyCapUSD = 2.80
	}
	if cfg.Budget.TwitterCapUSD <= 0 {
		cfg.Budget.TwitterCapUSD = 2.50
	}
	if cfg.Filters.SimHashThreshold <= 0 {
		cfg.Filters.SimHashThreshold = 3
	}
	if cfg.Filters.CooldownMinutes <= 0 {
		cfg.Filters.CooldownMinutes = 30
	}
	if len(cfg.Search.AuthoritativeDomains) == 0 {
		cfg.Search.AuthoritativeDomains = DefaultAuthoritativeDomains()
	}
	return cfg, nil
}

func applyEnvOverrides(cfg *Config) {
	envStr := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				return v
			}
		}
		return ""
	}
	if v := envStr("INTEL_LISTEN_ADDR"); v != "" {
		cfg.Server.ListenAddr = v
	}
	if v := envStr("CAPITAL_WEB_ADDR"); v != "" {
		cfg.Server.CapitalWebAddr = v
	}
	if v := envStr("TUSHARE_TOKEN"); v != "" {
		cfg.Server.TushareToken = v
	}
	if v := envStr("INTEL_REGION"); v != "" {
		cfg.Server.Region = v
	}
	if v := envStr("SEC_USER_AGENT"); v != "" {
		cfg.Server.SECUserAgent = v
	}
	if v := envStr("INTEL_DB_PATH"); v != "" {
		cfg.Server.DBPath = v
	}
	if v := envStr("INTEL_API_TOKEN"); v != "" {
		cfg.Server.APIToken = v
	}
	if v := envStr("INTEL_PUBLIC_URL"); v != "" {
		cfg.Server.PublicURL = v
	}
	if v := envStr("INTEL_ALLOWED_ORIGINS"); v != "" {
		var origins []string
		for _, o := range strings.Split(v, ",") {
			if o = strings.TrimSpace(o); o != "" {
				origins = append(origins, o)
			}
		}
		if len(origins) > 0 {
			cfg.Server.AllowedOrigins = origins
		}
	}
	if v := envStr("INTEL_LLM_BASE_URL", "OPENCODE_GO_BASE_URL"); v != "" {
		cfg.LLM.BaseURL = v
	}
	if v := envStr("INTEL_LLM_API_KEY", "OPENCODE_GO_API_KEY", "OPENAI_API_KEY"); v != "" {
		cfg.LLM.APIKey = v
	}
	if v := envStr("INTEL_EMBEDDING_BASE_URL"); v != "" {
		cfg.Filters.SemanticDedup.EmbeddingBaseURL = v
	}
	if v := envStr("INTEL_EMBEDDING_API_KEY"); v != "" {
		cfg.Filters.SemanticDedup.EmbeddingAPIKey = v
	}
	if v := envStr("INTEL_EMBEDDING_MODEL"); v != "" {
		cfg.Filters.SemanticDedup.EmbeddingModel = v
	}
	if v := envStr("INTEL_EMBEDDING_DIMENSIONS"); v != "" {
		if d, err := strconv.Atoi(v); err == nil && d > 0 {
			cfg.Filters.SemanticDedup.EmbeddingDimensions = d
		}
	}
	if strings.TrimSpace(cfg.Filters.SemanticDedup.EmbeddingAPIKey) == "" {
		if strings.Contains(strings.ToLower(cfg.Filters.SemanticDedup.EmbeddingBaseURL), "opencode.ai") {
			cfg.Filters.SemanticDedup.EmbeddingAPIKey = envStr("OPENCODE_GO_API_KEY", "INTEL_LLM_API_KEY")
		} else {
			cfg.Filters.SemanticDedup.EmbeddingAPIKey = envStr("OPENAI_API_KEY", "OPENCODE_GO_API_KEY", "INTEL_LLM_API_KEY")
		}
		if strings.TrimSpace(cfg.Filters.SemanticDedup.EmbeddingAPIKey) == "" {
			cfg.Filters.SemanticDedup.EmbeddingAPIKey = strings.TrimSpace(cfg.LLM.APIKey)
		}
	}
	if v := envStr("BRAVE_API_KEY"); v != "" {
		cfg.Search.BraveAPIKey = v
	}
	if v := envStr("TAVILY_API_KEY"); v != "" {
		cfg.Search.TavilyAPIKey = v
	}
	if v := envStr("INTEL_AUTHORITATIVE_DOMAINS"); v != "" {
		var domains []string
		for _, d := range strings.Split(v, ",") {
			if d = strings.TrimSpace(d); d != "" {
				domains = append(domains, d)
			}
		}
		if len(domains) > 0 {
			cfg.Search.AuthoritativeDomains = domains
		}
	}
	if v := envStr("TWITTERAPI_IO_KEY"); v != "" {
		cfg.TwitterAPI.APIKey = v
		cfg.TwitterAPI.Enabled = true
	}
	if v := envStr("FINNHUB_API_KEY"); v != "" {
		cfg.Finnhub.APIKey = v
		cfg.Finnhub.Enabled = true
	}
	if v := envStr("FEISHU_WEBHOOK_URL"); v != "" {
		cfg.Notify.FeishuWebhook = v
	}
	if v := envStr("FEISHU_WEBHOOK_SECRET"); v != "" {
		cfg.Notify.FeishuSecret = v
	}
	if v := envStr("FEISHU_APP_ID"); v != "" && cfg.Notify.FeishuAppID == "" {
		cfg.Notify.FeishuAppID = v
	}
	if v := envStr("FEISHU_APP_SECRET"); v != "" && cfg.Notify.FeishuAppSecret == "" {
		cfg.Notify.FeishuAppSecret = v
	}
	if v := envStr("INTEL_FEISHU_CHAT_ID", "FEISHU_HOME_CHANNEL"); v != "" && cfg.Notify.FeishuChatID == "" {
		cfg.Notify.FeishuChatID = v
	}
	if v := envStr("FCM_SERVICE_ACCOUNT_PATH"); v != "" {
		cfg.Notify.FCMServiceAccountPath = v
	}
	if v := envStr("FCM_PROJECT_ID"); v != "" {
		cfg.Notify.FCMProjectID = v
	}
	if v := envStr("RESEND_API_KEY", "INTEL_MAIL_RESEND_API_KEY"); v != "" {
		cfg.Mail.ResendAPIKey = v
	}
	if v := envStr("INTEL_MAIL_FROM", "RESEND_FROM"); v != "" {
		cfg.Mail.From = v
	}
	if v := envStr("INTEL_MAIL_RESEND_URL"); v != "" {
		cfg.Mail.ResendURL = v
	}
	if strings.TrimSpace(cfg.Mail.ResendURL) == "" {
		cfg.Mail.ResendURL = "https://api.resend.com/emails"
	}
	if v := envStr("INTEL_NODE_ROLE"); v != "" {
		cfg.HA.Role = v
	}
	if v := envStr("INTEL_NODE_ID"); v != "" {
		cfg.HA.NodeID = v
	}
	if v := envStr("INTEL_HA_PROBE_LISTEN"); v != "" {
		cfg.HA.ProbeListenAddr = v
	}
	if v := envStr("CF_API_TOKEN"); v != "" {
		cfg.HA.Cloudflare.APIToken = v
	}
	if v := envStr("CF_ZONE_ID"); v != "" {
		cfg.HA.Cloudflare.ZoneID = v
	}
	if v := envStr("CF_PRIMARY_TARGET"); v != "" {
		cfg.HA.Cloudflare.PrimaryTarget = v
	}
	if v := envStr("CF_STANDBY_TARGET"); v != "" {
		cfg.HA.Cloudflare.StandbyTarget = v
	}
	if v := envStr("INTEL_HA_SYNC_HOST"); v != "" {
		cfg.HA.SyncRemoteHost = v
	}
	if v := envStr("INTEL_HA_SYNC_USER"); v != "" {
		cfg.HA.SyncRemoteUser = v
	}
	if v := envStr("INTEL_HA_SYNC_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			cfg.HA.SyncRemotePort = p
		}
	}
	if v := envStr("INTEL_HA_SYNC_BIN"); v != "" {
		cfg.HA.SyncRemoteBin = v
	}
	if v := envStr("INTEL_HA_SYNC_OUT"); v != "" {
		cfg.HA.SyncRemoteOut = v
	}
	if v := envStr("INTEL_HUB_URL"); v != "" {
		cfg.Edge.HubURL = v
	}
	if v := envStr("INTEL_HUB_API_TOKEN"); v != "" {
		cfg.Edge.APIToken = v
	}
	if v := envStr("INTEL_EDGE_STATE_DB"); v != "" {
		cfg.Edge.StateDBPath = v
	}
}

// ExpandPath resolves a leading `~/` against the current user's home directory.
func ExpandPath(p string) string {
	return expandPath(p)
}

func expandPath(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			sub := strings.ReplaceAll(p[1:], `\`, `/`)
			return filepath.Join(home, sub)
		}
	}
	return p
}

func loadDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") || strings.HasPrefix(line, "export\t") {
			line = strings.TrimSpace(line[len("export"):])
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
	return sc.Err()
}
