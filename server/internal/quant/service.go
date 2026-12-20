package quant

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/capital"
	"intel-hub/internal/store"
)

const settingKeyRiskPolicy = "quant_risk_policy"

var shanghaiTZ = time.FixedZone("Asia/Shanghai", 8*3600)

type RiskPolicy struct {
	DryRunOnly               bool    `json:"dry_run_only"`
	KillSwitchActive         bool    `json:"kill_switch_active"`
	PaperAutoExecute         bool    `json:"paper_auto_execute"`
	AutoExecuteEmergencyStop bool    `json:"auto_execute_emergency_stop"`
	RealRequireApproval      bool    `json:"real_require_approval"`
	MaxOpenTrades            int     `json:"max_open_trades"`
	MaxStakeUSD              float64 `json:"max_stake_usd"`
	MaxDailyLossPct          float64 `json:"max_daily_loss_pct"`
	MaxDrawdownPct           float64 `json:"max_drawdown_pct"`
	ActiveStrategy           string  `json:"active_strategy"`
	Exchange                 string  `json:"exchange"`
	UpdatedAt                int64   `json:"updated_at"`
}

type StrategyTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	SourceRepo  string `json:"source_repo"`
	RepoURL     string `json:"repo_url"`
	Timeframe   string `json:"timeframe"`
	Style       string `json:"style"`
	RiskLevel   string `json:"risk_level"`
	Description string `json:"description"`
}

type OpenTrade struct {
	TradeID     int64   `json:"trade_id"`
	Pair        string  `json:"pair"`
	Side        string  `json:"side"`
	OpenRate    float64 `json:"open_rate"`
	CurrentRate float64 `json:"current_rate"`
	StakeUSD    float64 `json:"stake_usd"`
	ProfitRatio float64 `json:"profit_ratio"`
	ProfitUSD   float64 `json:"profit_usd"`
	OpenDate    string  `json:"open_date"`
}

type ProfitSummary struct {
	TotalClosedUSD  float64 `json:"total_closed_usd"`
	TotalClosedPct  float64 `json:"total_closed_pct"`
	TradeCount      int     `json:"trade_count"`
	WinCount        int     `json:"win_count"`
	LossCount       int     `json:"loss_count"`
	WinRatePct      float64 `json:"win_rate_pct"`
	BestPair        string  `json:"best_pair"`
	MaxDrawdownPct  float64 `json:"max_drawdown_pct"`
	CurrentBalanceU float64 `json:"current_balance_usd"`
}

type ClosedTrade struct {
	TradeID     int64   `json:"trade_id"`
	Pair        string  `json:"pair"`
	Side        string  `json:"side"`
	OpenRate    float64 `json:"open_rate"`
	CloseRate   float64 `json:"close_rate"`
	StakeUSD    float64 `json:"stake_usd"`
	ProfitRatio float64 `json:"profit_ratio"`
	ProfitUSD   float64 `json:"profit_usd"`
	OpenDate    string  `json:"open_date"`
	CloseDate   string  `json:"close_date"`
	ExitReason  string  `json:"exit_reason"`
	IsOpen      bool    `json:"is_open"`
}

type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Logger  string `json:"logger"`
	Message string `json:"message"`
}

type SignalCandidate struct {
	Symbol        string  `json:"symbol"`
	Action        string  `json:"action"` // long_bias | short_squeeze_watch | overheat_caution
	StrengthScore int     `json:"strength_score"`
	PriceUSD      float64 `json:"price_usd"`
	FundingAnnual float64 `json:"funding_annual"`
	TakerNetUSD   float64 `json:"taker_net_usd"`
	TotalOIUSD    float64 `json:"total_oi_usd"`
	Rationale     string  `json:"rationale"`
}

type SidecarLiveConfig struct {
	DryRun        bool    `json:"dry_run"`
	MaxOpenTrades int     `json:"max_open_trades"`
	StakeAmount   float64 `json:"stake_amount,omitempty"`
	StakeRaw      string  `json:"stake_raw,omitempty"`
	StakeCurrency string  `json:"stake_currency,omitempty"`
	Exchange      string  `json:"exchange,omitempty"`
	Strategy      string  `json:"strategy,omitempty"`
	Timeframe     string  `json:"timeframe,omitempty"`
	State         string  `json:"state,omitempty"`
}

type OverviewPayload struct {
	SidecarConfigured bool               `json:"sidecar_configured"`
	SidecarConnected  bool               `json:"sidecar_connected"`
	SidecarState      string             `json:"sidecar_state"` // running | stopped | offline
	SidecarError      string             `json:"sidecar_error,omitempty"`
	StrategyRunning   string             `json:"strategy_running,omitempty"`
	Timeframe         string             `json:"timeframe,omitempty"`
	LastHeartbeat     string             `json:"last_heartbeat,omitempty"`
	SidecarConfig     *SidecarLiveConfig `json:"sidecar_config,omitempty"`
	PolicyMismatches  []string           `json:"policy_mismatches,omitempty"`
	Policy            RiskPolicy         `json:"policy"`
	Profit            ProfitSummary      `json:"profit"`
	OpenTrades        []OpenTrade        `json:"open_trades"`
	RecentTrades      []ClosedTrade      `json:"recent_trades"`
	RecentLogs        []LogEntry         `json:"recent_logs"`
	Whitelist         []string           `json:"whitelist"`
	Signals           []SignalCandidate  `json:"signals"`
	Strategies        []StrategyTemplate `json:"strategies"`
	UpdatedAt         int64              `json:"updated_at"`
}

func DefaultRiskPolicy() RiskPolicy {
	return RiskPolicy{
		DryRunOnly:               true,
		KillSwitchActive:         false,
		PaperAutoExecute:         true,
		AutoExecuteEmergencyStop: true,
		RealRequireApproval:      true,
		MaxOpenTrades:            3,
		MaxStakeUSD:              500,
		MaxDailyLossPct:          3.0,
		MaxDrawdownPct:           10.0,
		ActiveStrategy:           "MultiTimeframeTrendBreakout",
		Exchange:                 "okx",
	}
}

func Catalog() []StrategyTemplate {
	return []StrategyTemplate{
		{
			ID:          "MultiTimeframeTrendBreakout",
			Name:        "多周期趋势突破 (EMA + ADX + Donchian)",
			SourceRepo:  "iterativv/NostalgiaForInfinity",
			RepoURL:     "https://github.com/iterativv/NostalgiaForInfinity",
			Timeframe:   "1h",
			Style:       "趋势跟踪",
			RiskLevel:   "中等 (-5% 硬止损 + 追踪止盈)",
			Description: "结合 EMA 20/50/200 多头排列、ADX>22 趋势强度过滤与 20 周期唐奇安通道突破。",
		},
		{
			ID:          "FundingRateMeanReversion",
			Name:        "超卖与资金费率均值回归 (RSI + BBANDS)",
			SourceRepo:  "freqtrade/freqtrade-strategies",
			RepoURL:     "https://github.com/freqtrade/freqtrade-strategies",
			Timeframe:   "15m",
			Style:       "均值回归",
			RiskLevel:   "保守 (-4% 硬止损)",
			Description: "在恐慌超卖且价格触及布林下轨时分批低吸，配合动态 RSI 回暖止盈，适合震荡与高波动洗盘行情。",
		},
		{
			ID:          "IntelHubFirsthandSignal",
			Name:        "IntelHub 一手资金流联动策略",
			SourceRepo:  "IntelHub/deploy/freqtrade",
			RepoURL:     "https://github.com/freqtrade/freqtrade",
			Timeframe:   "15m",
			Style:       "事件/资金流驱动",
			RiskLevel:   "均衡 (-4% 硬止损 + 资金共振过滤)",
			Description: "直接读取本地 IntelHub OKX 1H 主动净流入与 Hyperliquid 全网费率偏置，只在买盘净流入且未过热时开多。",
		},
	}
}

type Service struct {
	st          *store.Store
	capRepoMu   sync.RWMutex
	capRepo     *capital.Repo
	http        *http.Client
	sidecarMu   sync.RWMutex
	sidecarURL  string
	sidecarUser string
	sidecarPass string

	policyMu sync.Mutex
}

func NewService(st *store.Store, capRepo *capital.Repo) *Service {
	return &Service{
		st:          st,
		capRepo:     capRepo,
		http:        &http.Client{Timeout: 6 * time.Second},
		sidecarURL:  strings.TrimRight(strings.TrimSpace(os.Getenv("QUANT_FREQTRADE_URL")), "/"),
		sidecarUser: strings.TrimSpace(os.Getenv("QUANT_FREQTRADE_USER")),
		sidecarPass: strings.TrimSpace(os.Getenv("QUANT_FREQTRADE_PASS")),
	}
}

func (s *Service) SetCapitalRepo(repo *capital.Repo) {
	s.capRepoMu.Lock()
	s.capRepo = repo
	s.capRepoMu.Unlock()
}

// ConfigureSidecar overrides sidecar connection parameters (used in unit tests or runtime hot-reload).
func (s *Service) ConfigureSidecar(baseURL, user, pass string) {
	s.sidecarMu.Lock()
	s.sidecarURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	s.sidecarUser = strings.TrimSpace(user)
	s.sidecarPass = strings.TrimSpace(pass)
	s.sidecarMu.Unlock()
}

// SidecarConfig returns the current thread-safe Freqtrade sidecar credentials.
func (s *Service) SidecarConfig() (baseURL, user, pass string) {
	s.sidecarMu.RLock()
	defer s.sidecarMu.RUnlock()
	return s.sidecarURL, s.sidecarUser, s.sidecarPass
}

func (s *Service) getCapRepo() *capital.Repo {
	s.capRepoMu.RLock()
	defer s.capRepoMu.RUnlock()
	return s.capRepo
}

func normalizePolicy(p RiskPolicy) RiskPolicy {
	def := DefaultRiskPolicy()
	if p.MaxOpenTrades < 1 || p.MaxOpenTrades > 10 {
		p.MaxOpenTrades = def.MaxOpenTrades
	}
	if p.MaxStakeUSD < 10 || p.MaxStakeUSD > 50000 || math.IsNaN(p.MaxStakeUSD) {
		p.MaxStakeUSD = def.MaxStakeUSD
	}
	if p.MaxDailyLossPct < 0.5 || p.MaxDailyLossPct > 25.0 || math.IsNaN(p.MaxDailyLossPct) {
		p.MaxDailyLossPct = def.MaxDailyLossPct
	}
	if p.MaxDrawdownPct < 1.0 || p.MaxDrawdownPct > 50.0 || math.IsNaN(p.MaxDrawdownPct) {
		p.MaxDrawdownPct = def.MaxDrawdownPct
	}
	p.ActiveStrategy = strings.TrimSpace(p.ActiveStrategy)
	if p.ActiveStrategy == "" {
		p.ActiveStrategy = def.ActiveStrategy
	}
	p.Exchange = strings.ToLower(strings.TrimSpace(p.Exchange))
	if p.Exchange != "okx" && p.Exchange != "binance" && p.Exchange != "hyperliquid" {
		p.Exchange = def.Exchange
	}
	return p
}

func (s *Service) LoadPolicy(ctx context.Context) RiskPolicy {
	p := DefaultRiskPolicy()
	if s.st == nil {
		return p
	}
	raw, err := s.st.GetSetting(ctx, settingKeyRiskPolicy)
	if err != nil || strings.TrimSpace(raw) == "" {
		return p
	}
	// Preserve safe true defaults when migrating legacy JSON blobs missing the new execution flags.
	var overlay struct {
		PaperAutoExecute         *bool `json:"paper_auto_execute"`
		AutoExecuteEmergencyStop *bool `json:"auto_execute_emergency_stop"`
		RealRequireApproval      *bool `json:"real_require_approval"`
	}
	if json.Unmarshal([]byte(raw), &p) != nil {
		return DefaultRiskPolicy()
	}
	if json.Unmarshal([]byte(raw), &overlay) == nil {
		if overlay.PaperAutoExecute == nil {
			p.PaperAutoExecute = true
		}
		if overlay.AutoExecuteEmergencyStop == nil {
			p.AutoExecuteEmergencyStop = true
		}
		if overlay.RealRequireApproval == nil {
			p.RealRequireApproval = true
		}
	}
	return normalizePolicy(p)
}

func (s *Service) SavePolicy(ctx context.Context, next RiskPolicy) (RiskPolicy, error) {
	s.policyMu.Lock()
	defer s.policyMu.Unlock()
	clean := normalizePolicy(next)
	clean.UpdatedAt = time.Now().Unix()
	if s.st == nil {
		return clean, fmt.Errorf("store unavailable")
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return clean, err
	}
	if err := s.st.SetSetting(ctx, settingKeyRiskPolicy, string(b)); err != nil {
		return clean, err
	}
	return clean, nil
}

func (s *Service) sidecarReq(ctx context.Context, method, path string, body any) ([]byte, error) {
	baseURL, user, pass := s.SidecarConfig()
	if baseURL == "" {
		return nil, fmt.Errorf("sidecar not configured")
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("freqtrade http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

func BuildSignalCandidates(snaps []capital.CryptoMarketSnapshot) []SignalCandidate {
	out := make([]SignalCandidate, 0, len(snaps))
	for _, c := range snaps {
		if c.SpotPriceUSD <= 0 {
			continue
		}
		switch {
		case c.OKXTakerNetUSD >= 1.5e7 && c.OKXFundingAnnual < 35.0:
			out = append(out, SignalCandidate{
				Symbol:        c.Symbol,
				Action:        "long_bias",
				StrengthScore: 8,
				PriceUSD:      c.SpotPriceUSD,
				FundingAnnual: c.OKXFundingAnnual,
				TakerNetUSD:   c.OKXTakerNetUSD,
				TotalOIUSD:    c.TotalOIUSD,
				Rationale:     fmt.Sprintf("1H 主动净买入 $%.1fM 且年化费率 %.1f%% 未过热，具备顺势做多共振条件", c.OKXTakerNetUSD/1e6, c.OKXFundingAnnual),
			})
		case c.OKXFundingAnnual <= -12.0 && c.TotalOIUSD >= 1e8:
			out = append(out, SignalCandidate{
				Symbol:        c.Symbol,
				Action:        "short_squeeze_watch",
				StrengthScore: 9,
				PriceUSD:      c.SpotPriceUSD,
				FundingAnnual: c.OKXFundingAnnual,
				TakerNetUSD:   c.OKXTakerNetUSD,
				TotalOIUSD:    c.TotalOIUSD,
				Rationale:     fmt.Sprintf("深度负费率 %.1f%% 叠加高 OI $%.1fM，空头拥挤度高，观察轧空反转突破", c.OKXFundingAnnual, c.TotalOIUSD/1e6),
			})
		case c.OKXFundingAnnual >= 35.0:
			out = append(out, SignalCandidate{
				Symbol:        c.Symbol,
				Action:        "overheat_caution",
				StrengthScore: 7,
				PriceUSD:      c.SpotPriceUSD,
				FundingAnnual: c.OKXFundingAnnual,
				TakerNetUSD:   c.OKXTakerNetUSD,
				TotalOIUSD:    c.TotalOIUSD,
				Rationale:     fmt.Sprintf("年化资金费率飙升至 %.1f%%，杠杆多头过热，禁止追高并收紧止盈", c.OKXFundingAnnual),
			})
		}
	}
	return out
}

// parseFlexInt parses JSON integers encoded as int, float (e.g. 3.0), string, "unlimited", +inf, or null.
func parseFlexInt(raw json.RawMessage) (int, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, false
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		if math.IsNaN(f) || math.IsInf(f, -1) {
			return 0, false
		}
		if math.IsInf(f, 1) || f > math.MaxInt32 {
			return -1, true
		}
		if f < math.MinInt32 {
			return 0, false
		}
		return int(math.Round(f)), true
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		norm := strings.ToLower(strings.TrimSpace(str))
		if norm == "unlimited" || norm == "inf" || norm == "+inf" || norm == "infinity" {
			return -1, true
		}
		if v, err := strconv.ParseFloat(norm, 64); err == nil {
			if math.IsNaN(v) || math.IsInf(v, -1) {
				return 0, false
			}
			if math.IsInf(v, 1) || v > math.MaxInt32 {
				return -1, true
			}
			if v < math.MinInt32 {
				return 0, false
			}
			return int(math.Round(v)), true
		}
	}
	return 0, false
}

func (s *Service) fetchSidecarConfig(ctx context.Context) (*SidecarLiveConfig, error) {
	rawCfg, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/show_config", nil)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		State         string          `json:"state"`
		Strategy      string          `json:"strategy"`
		Timeframe     string          `json:"timeframe"`
		DryRun        *bool           `json:"dry_run"`
		MaxOpenTrades json.RawMessage `json:"max_open_trades"`
		StakeAmount   json.RawMessage `json:"stake_amount"`
		StakeCurrency string          `json:"stake_currency"`
		Exchange      string          `json:"exchange"`
	}
	if err := json.Unmarshal(rawCfg, &cfg); err != nil {
		return nil, fmt.Errorf("parse sidecar show_config: %w", err)
	}
	maxTrades, _ := parseFlexInt(cfg.MaxOpenTrades)
	live := &SidecarLiveConfig{
		// Fail-safe: missing dry_run is treated as false (live mode) so start guard cannot be bypassed.
		DryRun:        cfg.DryRun != nil && *cfg.DryRun,
		MaxOpenTrades: maxTrades,
		StakeCurrency: strings.TrimSpace(cfg.StakeCurrency),
		Exchange:      strings.ToLower(strings.TrimSpace(cfg.Exchange)),
		Strategy:      strings.TrimSpace(cfg.Strategy),
		Timeframe:     strings.TrimSpace(cfg.Timeframe),
		State:         strings.ToLower(strings.TrimSpace(cfg.State)),
	}
	if len(cfg.StakeAmount) > 0 {
		var amt float64
		if json.Unmarshal(cfg.StakeAmount, &amt) == nil {
			live.StakeAmount = amt
		} else {
			var rawStr string
			if json.Unmarshal(cfg.StakeAmount, &rawStr) == nil {
				live.StakeRaw = strings.TrimSpace(rawStr)
			} else {
				live.StakeRaw = strings.TrimSpace(string(cfg.StakeAmount))
			}
		}
	}
	return live, nil
}

func computePolicyMismatches(pol RiskPolicy, live *SidecarLiveConfig) []string {
	if live == nil {
		return nil
	}
	var out []string
	if pol.DryRunOnly && !live.DryRun {
		out = append(out, "运行模式高危冲突：本地风控为仅模拟盘 (Dry-Run Only)，但 Sidecar 实际处于实盘 (dry_run=false)")
	} else if !pol.DryRunOnly && live.DryRun {
		out = append(out, "运行模式差异：本地未限制模拟盘，但 Sidecar 实际处于模拟盘 (dry_run=true)")
	}
	if live.Strategy != "" && pol.ActiveStrategy != "" && !strings.EqualFold(live.Strategy, strings.TrimSpace(pol.ActiveStrategy)) {
		out = append(out, fmt.Sprintf("策略不一致：本地选择 %s，Sidecar 实际运行 %s", pol.ActiveStrategy, live.Strategy))
	}
	if live.Exchange != "" && pol.Exchange != "" && !strings.EqualFold(live.Exchange, strings.TrimSpace(pol.Exchange)) {
		out = append(out, fmt.Sprintf("交易所不一致：本地选择 %s，Sidecar 实际配置 %s", strings.ToUpper(pol.Exchange), strings.ToUpper(live.Exchange)))
	}
	if live.MaxOpenTrades < 0 && pol.MaxOpenTrades > 0 {
		out = append(out, fmt.Sprintf("最大持仓数不一致：本地上限 %d，Sidecar 为无限制 (%d)", pol.MaxOpenTrades, live.MaxOpenTrades))
	} else if live.MaxOpenTrades > 0 && pol.MaxOpenTrades > 0 && live.MaxOpenTrades != pol.MaxOpenTrades {
		out = append(out, fmt.Sprintf("最大持仓数不一致：本地上限 %d，Sidecar 实际 %d", pol.MaxOpenTrades, live.MaxOpenTrades))
	}
	if pol.MaxStakeUSD > 0 {
		if strings.EqualFold(live.StakeRaw, "unlimited") {
			out = append(out, fmt.Sprintf("单笔仓位冲突：本地上限 $%.0f，Sidecar 实际配置为 unlimited", pol.MaxStakeUSD))
		} else if live.StakeAmount > pol.MaxStakeUSD {
			out = append(out, fmt.Sprintf("单笔仓位超限：本地上限 $%.0f，Sidecar 实际 $%.0f", pol.MaxStakeUSD, live.StakeAmount))
		}
	}
	return out
}

func (s *Service) Overview(ctx context.Context) OverviewPayload {
	policy := s.LoadPolicy(ctx)
	sidecarURL, _, _ := s.SidecarConfig()
	ov := OverviewPayload{
		SidecarConfigured: sidecarURL != "",
		SidecarState:      "offline",
		Policy:            policy,
		OpenTrades:        []OpenTrade{},
		RecentTrades:      []ClosedTrade{},
		RecentLogs:        []LogEntry{},
		Whitelist:         []string{},
		Signals:           []SignalCandidate{},
		Strategies:        Catalog(),
		UpdatedAt:         time.Now().Unix(),
	}

	if repo := s.getCapRepo(); repo != nil {
		if snaps, err := repo.ListCryptoSnapshots(ctx); err == nil {
			ov.Signals = BuildSignalCandidates(snaps)
		}
	}

	if sidecarURL == "" {
		return ov
	}

	liveCfg, err := s.fetchSidecarConfig(ctx)
	if err != nil {
		ov.SidecarError = err.Error()
		return ov
	}
	ov.SidecarConnected = true
	ov.StrategyRunning = liveCfg.Strategy
	ov.Timeframe = liveCfg.Timeframe
	if liveCfg.State != "" {
		ov.SidecarState = liveCfg.State
	} else {
		ov.SidecarState = "running"
	}
	ov.SidecarConfig = liveCfg
	ov.PolicyMismatches = computePolicyMismatches(policy, liveCfg)

	// Fetch status, profit, balance, whitelist, closed trades, and logs concurrently.
	var (
		openTrades   []OpenTrade
		profitSum    ProfitSummary
		hasProfit    bool
		balanceTotal float64
		hasBalance   bool
		whitelist    []string
		recentTrades []ClosedTrade
		recentLogs   []LogEntry
		heartbeat    string
		wg           sync.WaitGroup
	)

	wg.Add(6)
	go func() {
		defer wg.Done()
		rawStatus, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/status", nil)
		if err != nil {
			return
		}
		var trades []struct {
			TradeID     int64   `json:"trade_id"`
			Pair        string  `json:"pair"`
			IsShort     bool    `json:"is_short"`
			OpenRate    float64 `json:"open_rate"`
			CurrentRate float64 `json:"current_rate"`
			StakeAmount float64 `json:"stake_amount"`
			ProfitRatio float64 `json:"profit_ratio"`
			ProfitAbs   float64 `json:"profit_abs"`
			OpenDate    string  `json:"open_date"`
		}
		if json.Unmarshal(rawStatus, &trades) == nil {
			for _, tr := range trades {
				side := "LONG"
				if tr.IsShort {
					side = "SHORT"
				}
				openTrades = append(openTrades, OpenTrade{
					TradeID:     tr.TradeID,
					Pair:        tr.Pair,
					Side:        side,
					OpenRate:    tr.OpenRate,
					CurrentRate: tr.CurrentRate,
					StakeUSD:    tr.StakeAmount,
					ProfitRatio: tr.ProfitRatio,
					ProfitUSD:   tr.ProfitAbs,
					OpenDate:    tr.OpenDate,
				})
			}
		}
	}()

	go func() {
		defer wg.Done()
		rawProfit, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/profit", nil)
		if err != nil {
			return
		}
		var pf struct {
			ProfitClosedCoin        float64 `json:"profit_closed_coin"`
			ProfitClosedPercentMean float64 `json:"profit_closed_percent_mean"`
			TradeCount              int     `json:"trade_count"`
			WinningTrades           int     `json:"winning_trades"`
			LosingTrades            int     `json:"losing_trades"`
			Winrate                 float64 `json:"winrate"`
			BestPair                string  `json:"best_pair"`
			MaxDrawdown             float64 `json:"max_drawdown"`
		}
		if json.Unmarshal(rawProfit, &pf) == nil {
			profitSum = ProfitSummary{
				TotalClosedUSD: pf.ProfitClosedCoin,
				TotalClosedPct: pf.ProfitClosedPercentMean,
				TradeCount:     pf.TradeCount,
				WinCount:       pf.WinningTrades,
				LossCount:      pf.LosingTrades,
				WinRatePct:     pf.Winrate * 100,
				BestPair:       pf.BestPair,
				MaxDrawdownPct: pf.MaxDrawdown * 100,
			}
			hasProfit = true
		}
	}()

	go func() {
		defer wg.Done()
		rawBal, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/balance", nil)
		if err != nil {
			return
		}
		var bal struct {
			Total float64 `json:"total"`
		}
		if json.Unmarshal(rawBal, &bal) == nil {
			balanceTotal = bal.Total
			hasBalance = true
		}
	}()

	go func() {
		defer wg.Done()
		rawWL, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/whitelist", nil)
		if err != nil {
			return
		}
		var wl struct {
			Whitelist []string `json:"whitelist"`
		}
		if json.Unmarshal(rawWL, &wl) == nil && wl.Whitelist != nil {
			whitelist = wl.Whitelist
		}
	}()

	go func() {
		defer wg.Done()
		rawTrades, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/trades?limit=20", nil)
		if err != nil {
			return
		}
		var resp struct {
			Trades []struct {
				TradeID     int64   `json:"trade_id"`
				Pair        string  `json:"pair"`
				IsShort     bool    `json:"is_short"`
				IsOpen      bool    `json:"is_open"`
				OpenRate    float64 `json:"open_rate"`
				CloseRate   float64 `json:"close_rate"`
				StakeAmount float64 `json:"stake_amount"`
				ProfitRatio float64 `json:"profit_ratio"`
				ProfitAbs   float64 `json:"profit_abs"`
				OpenDate    string  `json:"open_date"`
				CloseDate   string  `json:"close_date"`
				ExitReason  string  `json:"exit_reason"`
			} `json:"trades"`
		}
		if json.Unmarshal(rawTrades, &resp) == nil {
			for i := len(resp.Trades) - 1; i >= 0; i-- {
				tr := resp.Trades[i]
				if tr.IsOpen {
					continue
				}
				side := "LONG"
				if tr.IsShort {
					side = "SHORT"
				}
				recentTrades = append(recentTrades, ClosedTrade{
					TradeID:     tr.TradeID,
					Pair:        tr.Pair,
					Side:        side,
					OpenRate:    tr.OpenRate,
					CloseRate:   tr.CloseRate,
					StakeUSD:    tr.StakeAmount,
					ProfitRatio: tr.ProfitRatio,
					ProfitUSD:   tr.ProfitAbs,
					OpenDate:    tr.OpenDate,
					CloseDate:   tr.CloseDate,
					ExitReason:  tr.ExitReason,
					IsOpen:      false,
				})
			}
		}
	}()

	go func() {
		defer wg.Done()
		rawLogs, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/logs?limit=20", nil)
		if err != nil {
			return
		}
		var resp struct {
			Logs [][]any `json:"logs"`
		}
		if json.Unmarshal(rawLogs, &resp) == nil {
			for i := len(resp.Logs) - 1; i >= 0; i-- {
				row := resp.Logs[i]
				if len(row) < 5 {
					continue
				}
				tStr := fmt.Sprint(row[0])
				if ms, ok := row[1].(float64); ok && ms > 1e12 {
					tStr = time.UnixMilli(int64(ms)).In(shanghaiTZ).Format("15:04:05")
				}
				logger := fmt.Sprint(row[2])
				level := fmt.Sprint(row[3])
				msg := fmt.Sprint(row[4])
				if heartbeat == "" && strings.Contains(msg, "Bot heartbeat") {
					heartbeat = tStr
				}
				recentLogs = append(recentLogs, LogEntry{
					Time:    tStr,
					Level:   level,
					Logger:  logger,
					Message: msg,
				})
			}
		}
	}()

	wg.Wait()
	if len(openTrades) > 0 {
		ov.OpenTrades = openTrades
	}
	if hasProfit {
		ov.Profit = profitSum
	}
	if hasBalance {
		ov.Profit.CurrentBalanceU = balanceTotal
	}
	if len(whitelist) > 0 {
		ov.Whitelist = whitelist
	}
	if len(recentTrades) > 0 {
		ov.RecentTrades = recentTrades
	}
	if len(recentLogs) > 0 {
		ov.RecentLogs = recentLogs
	}
	ov.LastHeartbeat = heartbeat

	return ov
}

// SetKillSwitch engages or releases the emergency circuit breaker.
// Engaging sends /stopbuy -> /forceexit all -> /stop to the Freqtrade sidecar if configured.
func (s *Service) SetKillSwitch(ctx context.Context, active bool) (RiskPolicy, error) {
	cur := s.LoadPolicy(ctx)
	cur.KillSwitchActive = active
	saved, err := s.SavePolicy(ctx, cur)
	if err != nil {
		return saved, err
	}
	sidecarURL, _, _ := s.SidecarConfig()
	if active && sidecarURL != "" {
		var errs []string
		if _, err := s.sidecarReq(ctx, http.MethodPost, "/api/v1/stopbuy", nil); err != nil {
			errs = append(errs, "stopbuy: "+err.Error())
		}
		if _, err := s.sidecarReq(ctx, http.MethodPost, "/api/v1/forceexit", map[string]string{"tradeid": "all"}); err != nil {
			errs = append(errs, "forceexit: "+err.Error())
		}
		if _, err := s.sidecarReq(ctx, http.MethodPost, "/api/v1/stop", nil); err != nil {
			errs = append(errs, "stop: "+err.Error())
		}
		if len(errs) > 0 {
			return saved, fmt.Errorf("kill-switch saved locally; sidecar errors: %s", strings.Join(errs, "; "))
		}
	}
	return saved, nil
}

func (s *Service) Control(ctx context.Context, action string) error {
	act := strings.ToLower(strings.TrimSpace(action))
	if act != "start" && act != "stop" && act != "reload_config" {
		return fmt.Errorf("unsupported quant action: %s", action)
	}
	pol := s.LoadPolicy(ctx)
	if act == "start" && pol.KillSwitchActive {
		return fmt.Errorf("紧急熔断开关 (Kill-Switch) 处于激活状态，请先解除熔断再启动交易")
	}
	sidecarURL, _, _ := s.SidecarConfig()
	if sidecarURL == "" {
		return fmt.Errorf("未配置 QUANT_FREQTRADE_URL，请先在「通道配置」或环境变量中配置 Freqtrade Sidecar")
	}
	if act == "start" {
		liveCfg, err := s.fetchSidecarConfig(ctx)
		if err != nil {
			return fmt.Errorf("无法核验 Sidecar 运行配置，已拒绝启动: %w", err)
		}
		if pol.DryRunOnly && !liveCfg.DryRun {
			return fmt.Errorf("风控拦截：本地策略要求仅模拟盘 (Dry-Run Only)，但 Sidecar 实际为实盘模式 (dry_run=false)，已硬拒绝启动")
		}
	}
	_, err := s.sidecarReq(ctx, http.MethodPost, "/api/v1/"+act, nil)
	return err
}
