package scorer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"intel-hub/internal/model"
)

var (
	// ErrCritiqueDailyLimit blocks excessive LLM spending once the daily Top-N cap is exhausted.
	ErrCritiqueDailyLimit = errors.New("daily Top-N quant critique cap reached")
	// ErrCritiqueNoAPIKey indicates upstream LLM credentials are unavailable.
	ErrCritiqueNoAPIKey = errors.New("upstream LLM API key not configured for critique")
)

const DefaultDailyCritiqueLimit = 10

// CandidateInput supplies distilled event + resonance context for on-demand bull/bear critique.
type CandidateInput struct {
	Symbol         string `json:"symbol"`
	Market         string `json:"market"`
	EventCode      string `json:"event_code"`
	SourceName     string `json:"source_name"`
	Title          string `json:"title"`
	Summary        string `json:"summary"`
	ResonanceScore int    `json:"resonance_score"`
	DayKey         string `json:"day_key"`
	DailyLimit     int    `json:"daily_limit"`
}

// CritiqueResult holds structured multi-angle bull/bear validation and strict invalidation criteria.
type CritiqueResult struct {
	Symbol           string `json:"symbol"`
	BullCase         string `json:"bull_case"`
	BearCase         string `json:"bear_case"`
	InvalidationRule string `json:"invalidation_rule"`
	HorizonDays      int    `json:"horizon_days"`
	Confidence       int    `json:"confidence"`
	ModelUsed        string `json:"model_used"`
}

// CritiqueCandidate runs on-demand Top 5-10 bull/bear questioning under monthly budget & daily Top-N caps.
func (c *Client) CritiqueCandidate(ctx context.Context, in CandidateInput) (CritiqueResult, error) {
	c.mu.RLock()
	provider := c.cfg.Provider
	apiKey := strings.TrimSpace(c.cfg.APIKey)
	baseURL := c.cfg.BaseURL
	strongModel := strings.TrimSpace(c.cfg.StrongModel)
	fallbackModel := strings.TrimSpace(c.cfg.FallbackModel)
	fastModel := strings.TrimSpace(c.cfg.FastModel)
	c.mu.RUnlock()

	if apiKey == "" {
		return CritiqueResult{}, ErrCritiqueNoAPIKey
	}
	if err := c.checkBudget(ctx, "quant_critique"); err != nil {
		return CritiqueResult{}, err
	}

	limit := in.DailyLimit
	if limit <= 0 {
		limit = DefaultDailyCritiqueLimit
	}
	dayKey := strings.TrimSpace(in.DayKey)
	if dayKey == "" {
		dayKey = time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600)).Format("2006-01-02")
	}
	c.critiqueMu.Lock()
	if c.critiqueDay != dayKey {
		c.critiqueDay = dayKey
		c.critiqueCount = 0
	}
	if c.critiqueCount >= limit {
		c.critiqueMu.Unlock()
		return CritiqueResult{}, fmt.Errorf("%w (%d/%d for %s)", ErrCritiqueDailyLimit, c.critiqueCount, limit, dayKey)
	}
	c.critiqueCount++
	c.critiqueMu.Unlock()

	sysPrompt := `你是严肃量化投研委员会首席多空辩手。请针对候选标的进行简明多空质疑，严格仅输出一个 JSON 对象，不要包含 Markdown 代码块或任何多余文字：
{"bull_case":"80字内看多核心催化与估值支撑","bear_case":"80字内最强反向空头质疑（利好兑现/估值透支/竞争风险）","invalidation_rule":"清晰可量化的证伪条件（如收盘跌破某价格或指标）","horizon_days":1-20整数,"confidence":0-100整数}`

	userPrompt := fmt.Sprintf("标的: %s (%s)\n信息源: %s\n多周期技术共振分: %d/100\n催化标题: %s\n事实摘要: %s",
		in.Symbol, in.Market, in.SourceName, in.ResonanceScore, in.Title, truncateRunes(in.Summary, 600))

	seen := map[string]bool{}
	var models []string
	for _, m := range []string{strongModel, fallbackModel, fastModel} {
		if m != "" && !seen[m] {
			seen[m] = true
			models = append(models, m)
		}
	}
	if len(models) == 0 {
		return CritiqueResult{}, fmt.Errorf("no LLM model configured")
	}

	msgs := []chatMsg{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: userPrompt},
	}

	var lastErr error
	for _, mdl := range models {
		content, usage, estimated, err := c.completeOnce(ctx, baseURL, apiKey, mdl, "intel-hub-critique", msgs, 0.2)
		if err != nil {
			lastErr = err
			continue
		}
		c.emitUsage(model.LLMUsageRecord{
			Provider:         provider,
			Model:            mdl,
			Scene:            "quant_critique",
			PromptTokens:     usage.PromptTokens,
			CompletionTokens: usage.CompletionTokens,
			TotalTokens:      usage.TotalTokens,
			Estimated:        estimated,
		})
		var parsed struct {
			BullCase         string `json:"bull_case"`
			BearCase         string `json:"bear_case"`
			InvalidationRule string `json:"invalidation_rule"`
			HorizonDays      int    `json:"horizon_days"`
			Confidence       int    `json:"confidence"`
		}
		if err := json.Unmarshal([]byte(extractJSONObject(content)), &parsed); err != nil {
			lastErr = err
			continue
		}
		if parsed.HorizonDays < 1 {
			parsed.HorizonDays = 5
		}
		if parsed.Confidence < 0 {
			parsed.Confidence = 0
		}
		if parsed.Confidence > 100 {
			parsed.Confidence = 100
		}
		return CritiqueResult{
			Symbol:           in.Symbol,
			BullCase:         strings.TrimSpace(parsed.BullCase),
			BearCase:         strings.TrimSpace(parsed.BearCase),
			InvalidationRule: strings.TrimSpace(parsed.InvalidationRule),
			HorizonDays:      parsed.HorizonDays,
			Confidence:       parsed.Confidence,
			ModelUsed:        mdl,
		}, nil
	}
	return CritiqueResult{}, fmt.Errorf("critique failed across models: %v", lastErr)
}
