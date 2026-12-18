package scorer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"intel-hub/internal/config"
)

func TestCritiqueCandidateBudgetAndDailyLimit(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"content": `{"bull_case":"Cloud acceleration","bear_case":"Capex drag","invalidation_rule":"Close < 180","horizon_days":5,"confidence":78}`,
					},
				},
			},
			"usage": map[string]int{"prompt_tokens": 100, "completion_tokens": 40, "total_tokens": 140},
		})
	}))
	defer ts.Close()

	cl := NewClient(config.LLMConfig{
		Provider:    "test",
		BaseURL:     ts.URL,
		APIKey:      "k",
		StrongModel: "deep-1",
	})

	// Budget guard blocks cleanly
	cl.SetBudgetGuard(func(ctx context.Context, scene string) error {
		if scene == "quant_critique" {
			return ErrBudgetExceeded
		}
		return nil
	})
	if _, err := cl.CritiqueCandidate(context.Background(), CandidateInput{Symbol: "US:AAPL", DayKey: "2026-04-20"}); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}

	// Clear budget guard and enforce daily cap=2
	cl.SetBudgetGuard(nil)
	res1, err := cl.CritiqueCandidate(context.Background(), CandidateInput{
		Symbol: "US:AAPL", Market: "US", Title: "AI Mac", ResonanceScore: 85, DayKey: "2026-04-20", DailyLimit: 2,
	})
	if err != nil || res1.Confidence != 78 || res1.InvalidationRule == "" {
		t.Fatalf("unexpected critique 1: res=%+v err=%v", res1, err)
	}
	if _, err := cl.CritiqueCandidate(context.Background(), CandidateInput{
		Symbol: "HK:00700", DayKey: "2026-04-20", DailyLimit: 2,
	}); err != nil {
		t.Fatalf("critique 2 failed: %v", err)
	}
	if _, err := cl.CritiqueCandidate(context.Background(), CandidateInput{
		Symbol: "CN:600519", DayKey: "2026-04-20", DailyLimit: 2,
	}); !errors.Is(err, ErrCritiqueDailyLimit) {
		t.Fatalf("expected ErrCritiqueDailyLimit on 3rd critique, got %v", err)
	}
}
