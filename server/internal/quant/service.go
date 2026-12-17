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
	"strings"
	"sync"
	"time"

	"intel-hub/internal/capital"
	"intel-hub/internal/store"
)

const settingKeyRiskPolicy = "quant_risk_policy"

var shanghaiTZ = time.FixedZone("Asia/Shanghai", 8*3600)

type RiskPolicy struct {
	DryRunOnly       bool    `json:"dry_run_only"`
	KillSwitchActive bool    `json:"kill_switch_active"`
	MaxOpenTrades    int     `json:"max_open_trades"`
	MaxStakeUSD      float64 `json:"max_stake_usd"`
	MaxDailyLossPct  float64 `json:"max_daily_loss_pct"`
	MaxDrawdownPct   float64 `json:"max_drawdown_pct"`
	ActiveStrategy   string  `json:"active_strategy"`
	Exchange         string  `json:"exchange"`
	UpdatedAt        int64   `json:"updated_at"`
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

type OverviewPayload struct {
	SidecarConfigured bool               `json:"sidecar_configured"`
	SidecarConnected  bool               `json:"sidecar_connected"`
	SidecarState      string             `json:"sidecar_state"` // running | stopped | offline
	SidecarError      string             `json:"sidecar_error,omitempty"`
	StrategyRunning   string             `json:"strategy_running,omitempty"`
	Timeframe         string             `json:"timeframe,omitempty"`
	LastHeartbeat     string             `json:"last_heartbeat,omitempty"`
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
		DryRunOnly:       true,
		KillSwitchActive: false,
		MaxOpenTrades:    3,
		MaxStakeUSD:      500,
		MaxDailyLossPct:  3.0,
		MaxDrawdownPct:   10.0,
		ActiveStrategy:   "MultiTimeframeTrendBreakout",
		Exchange:         "okx",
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

// ConfigureSidecar overrides sidecar connection parameters (used in unit tests or runtime setup).
func (s *Service) ConfigureSidecar(baseURL, user, pass string) {
	s.sidecarURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	s.sidecarUser = strings.TrimSpace(user)
	s.sidecarPass = strings.TrimSpace(pass)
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
	if json.Unmarshal([]byte(raw), &p) != nil {
		return DefaultRiskPolicy()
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
	if s.sidecarURL == "" {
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
	req, err := http.NewRequestWithContext(ctx, method, s.sidecarURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.sidecarUser != "" || s.sidecarPass != "" {
		req.SetBasicAuth(s.sidecarUser, s.sidecarPass)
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

func (s *Service) Overview(ctx context.Context) OverviewPayload {
	policy := s.LoadPolicy(ctx)
	ov := OverviewPayload{
		SidecarConfigured: s.sidecarURL != "",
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

	if s.sidecarURL == "" {
		return ov
	}

	// Fetch live Freqtrade config, status (open trades), and profit summary
	if rawCfg, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/show_config", nil); err == nil {
		var cfg struct {
			State     string `json:"state"`
			Strategy  string `json:"strategy"`
			Timeframe string `json:"timeframe"`
		}
		_ = json.Unmarshal(rawCfg, &cfg)
		ov.SidecarConnected = true
		ov.StrategyRunning = strings.TrimSpace(cfg.Strategy)
		ov.Timeframe = strings.TrimSpace(cfg.Timeframe)
		if strings.TrimSpace(cfg.State) != "" {
			ov.SidecarState = strings.ToLower(strings.TrimSpace(cfg.State))
		} else {
			ov.SidecarState = "running"
		}
	} else {
		ov.SidecarError = err.Error()
		return ov
	}

	if rawStatus, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/status", nil); err == nil {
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
				ov.OpenTrades = append(ov.OpenTrades, OpenTrade{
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
	}

	if rawProfit, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/profit", nil); err == nil {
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
			ov.Profit.TotalClosedUSD = pf.ProfitClosedCoin
			ov.Profit.TotalClosedPct = pf.ProfitClosedPercentMean
			ov.Profit.TradeCount = pf.TradeCount
			ov.Profit.WinCount = pf.WinningTrades
			ov.Profit.LossCount = pf.LosingTrades
			ov.Profit.WinRatePct = pf.Winrate * 100
			ov.Profit.BestPair = pf.BestPair
			ov.Profit.MaxDrawdownPct = pf.MaxDrawdown * 100
		}
	}

	if rawBal, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/balance", nil); err == nil {
		var bal struct {
			Total float64 `json:"total"`
		}
		if json.Unmarshal(rawBal, &bal) == nil {
			ov.Profit.CurrentBalanceU = bal.Total
		}
	}

	if rawWL, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/whitelist", nil); err == nil {
		var wl struct {
			Whitelist []string `json:"whitelist"`
		}
		if json.Unmarshal(rawWL, &wl) == nil && wl.Whitelist != nil {
			ov.Whitelist = wl.Whitelist
		}
	}

	if rawTrades, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/trades?limit=20", nil); err == nil {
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
				ov.RecentTrades = append(ov.RecentTrades, ClosedTrade{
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
	}

	if rawLogs, err := s.sidecarReq(ctx, http.MethodGet, "/api/v1/logs?limit=20", nil); err == nil {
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
				if ov.LastHeartbeat == "" && strings.Contains(msg, "Bot heartbeat") {
					ov.LastHeartbeat = tStr
				}
				ov.RecentLogs = append(ov.RecentLogs, LogEntry{
					Time:    tStr,
					Level:   level,
					Logger:  logger,
					Message: msg,
				})
			}
		}
	}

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
	if active && s.sidecarURL != "" {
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
	if s.sidecarURL == "" {
		return fmt.Errorf("未配置 QUANT_FREQTRADE_URL，请先按 deploy/freqtrade/README.md 启动 Freqtrade Sidecar")
	}
	_, err := s.sidecarReq(ctx, http.MethodPost, "/api/v1/"+act, nil)
	return err
}
