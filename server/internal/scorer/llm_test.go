package scorer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

func TestFetchSubscriptionQuotaAndCache(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zen/go/v1/usage" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		calls++
		cur := calls
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"usage": map[string]any{
				"rolling": map[string]any{"status": "ok", "percent": 15, "resetsAt": "2026-11-28T16:00:00.000Z"},
				"weekly":  map[string]any{"status": "ok", "percent": 25, "resetsAt": "2026-11-30T00:00:00.000Z"},
				"monthly": map[string]any{"status": "ok", "percent": cur * 10, "resetsAt": "2026-12-20T13:56:36.000Z"},
			},
		})
	}))
	defer srv.Close()

	c := NewClient(config.LLMConfig{
		Provider: "opencode-go",
		BaseURL:  srv.URL + "/zen/go/v1",
		APIKey:   "test-key",
	})

	q1 := c.FetchSubscriptionQuota(context.Background(), false)
	if q1 == nil || !q1.Available {
		t.Fatalf("expected available quota, got %+v", q1)
	}
	if q1.Rolling.RemainingPercent != 85 || q1.Monthly.UsedPercent != 10 || q1.Monthly.RemainingPercent != 90 {
		t.Fatalf("unexpected quota values: %+v", q1)
	}

	// Cached hit should not call upstream again
	q2 := c.FetchSubscriptionQuota(context.Background(), false)
	if q2.Monthly.UsedPercent != 10 {
		t.Fatalf("expected cached monthly 10%%, got %.1f%%", q2.Monthly.UsedPercent)
	}

	// Forced refresh should bypass cache
	q3 := c.FetchSubscriptionQuota(context.Background(), true)
	if q3.Monthly.UsedPercent != 20 || q3.Monthly.RemainingPercent != 80 {
		t.Fatalf("expected refreshed monthly 20%%, got %+v", q3.Monthly)
	}
}

func TestStreamAskUsageHookFallbackWithoutStreamOptions(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if _, hasOpts := req["stream_options"]; hasOpts {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"unsupported stream_options"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"测试结论\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":120,\"completion_tokens\":45,\"total_tokens\":165}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()

	c := NewClient(config.LLMConfig{
		Provider:    "opencode-go",
		BaseURL:     srv.URL,
		APIKey:      "k",
		StrongModel: "deepseek-v4.1-flash",
	})
	var got model.LLMUsageRecord
	c.SetUsageHook(func(rec model.LLMUsageRecord) { got = rec })

	full, mdl, err := c.StreamAskWithScene(context.Background(), "ask_history", "sys", "question", nil, func(string) error { return nil })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if full != "测试结论" || mdl != "deepseek-v4.1-flash" || attempts != 2 {
		t.Fatalf("unexpected stream result: full=%q mdl=%q attempts=%d", full, mdl, attempts)
	}
	if got.Scene != "ask_history" || got.PromptTokens != 120 || got.CompletionTokens != 45 || got.TotalTokens != 165 || got.Estimated {
		t.Fatalf("unexpected usage hook record: %+v", got)
	}
}

func TestUpdateSelectionPreservesGlobalAPIKeyOnSameProvider(t *testing.T) {
	c := NewClient(config.LLMConfig{
		Provider:  "opencode-go",
		BaseURL:   "https://opencode.ai/zen/go/v1",
		APIKey:    "global-secret-key",
		FastModel: "deepseek-v4.1-flash",
		Providers: []config.LLMProviderPreset{
			{Name: "opencode-go", BaseURL: "https://opencode.ai/zen/go/v1"},
			{Name: "other", BaseURL: "https://other.example/v1", APIKey: "other-key"},
		},
	})

	// Same provider model switch with empty preset key must NOT wipe global API key
	c.UpdateSelection(model.ModelSelection{Provider: "opencode-go", FastModel: "glm-5"})
	c.mu.RLock()
	gotKey := c.cfg.APIKey
	gotFast := c.cfg.FastModel
	c.mu.RUnlock()
	if gotKey != "global-secret-key" || gotFast != "glm-5" {
		t.Fatalf("expected preserved key and updated model, got key=%q fast=%q", gotKey, gotFast)
	}

	// Switching to a different preset replaces key; switching back with empty key clears previous provider's key
	c.UpdateSelection(model.ModelSelection{Provider: "other"})
	c.mu.RLock()
	otherKey := c.cfg.APIKey
	c.mu.RUnlock()
	if otherKey != "other-key" {
		t.Fatalf("expected other-key, got %q", otherKey)
	}
	c.UpdateSelection(model.ModelSelection{Provider: "opencode-go"})
	c.mu.RLock()
	clearedKey := c.cfg.APIKey
	c.mu.RUnlock()
	if clearedKey != "" {
		t.Fatalf("expected key to reset when changing provider without preset key, got %q", clearedKey)
	}
}

func TestParseScoreJSONVerifyQuery(t *testing.T) {
	raw := `{"score":9,"category":"world","zh_title":"特朗普呼吁避免打击伊朗","impact":"中东局势降温预期升温","entities":["Trump","Israel","Iran"],"primary_topic_key":"world:IRAN","verify_query":"Trump Israel Iran strike Netanyahu"}`
	res, err := parseScoreJSON(raw)
	if err != nil {
		t.Fatalf("parseScoreJSON error: %v", err)
	}
	if res.VerifyQuery != "Trump Israel Iran strike Netanyahu" || res.Score != 9 {
		t.Fatalf("unexpected parsed result: %+v", res)
	}
}

func TestJudgeDuplicateVerdictsAndWhitelistGuardrail(t *testing.T) {
	var replyContent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": replyContent}},
			},
			"usage": map[string]any{"prompt_tokens": 80, "completion_tokens": 25, "total_tokens": 105},
		})
	}))
	defer srv.Close()

	c := NewClient(config.LLMConfig{
		Provider:  "opencode-go",
		BaseURL:   srv.URL,
		APIKey:    "k",
		FastModel: "deepseek-v4.1-flash",
	})
	var gotUsage model.LLMUsageRecord
	c.SetUsageHook(func(rec model.LLMUsageRecord) { gotUsage = rec })

	cands := []DedupJudgeCandidate{
		{EventCode: "EVT-20261207-0001", ZhTitle: "英伟达遭反垄断调查", Impact: "美司法部发出传票", SourceName: "reuters", CosineSim: 0.81, HasCosine: true},
	}
	newEv := model.ScoreResult{Score: 9, Category: "finance", ZhTitle: "英伟达回应传票称未收到正式文件", Impact: "官方回应缓解市场恐慌"}
	raw := model.RawItem{SourceName: "bloomberg", Title: "Nvidia denies receiving DOJ subpoena"}

	// Case 1: valid UPDATE verdict
	replyContent = "```json\n{\"verdict\":\"UPDATE\",\"matched_code\":\"EVT-20261207-0001\",\"reason\":\"官方回应进展\",\"update_note\":\"英伟达官方澄清尚未收到正式传票\"}\n```"
	res, toks, err := c.JudgeDuplicate(context.Background(), newEv, raw, cands)
	if err != nil || toks != 105 {
		t.Fatalf("JudgeDuplicate failed: toks=%d err=%v", toks, err)
	}
	if res.Verdict != "UPDATE" || res.MatchedCode != "EVT-20261207-0001" || res.UpdateNote == "" {
		t.Fatalf("unexpected judge result: %+v", res)
	}
	if gotUsage.Scene != "dedup_judge" || gotUsage.TotalTokens != 105 {
		t.Fatalf("unexpected dedup_judge usage: %+v", gotUsage)
	}

	// Case 2: hallucinated matched_code outside candidate whitelist -> safe fallback to NEW
	replyContent = `{"verdict":"DUPLICATE","matched_code":"EVT-99999999-9999","reason":"hallucinated"}`
	res2, _, err := c.JudgeDuplicate(context.Background(), newEv, raw, cands)
	if err != nil || res2.Verdict != "NEW" || res2.MatchedCode != "" {
		t.Fatalf("expected hallucinated code to fall back to NEW, got %+v err=%v", res2, err)
	}
}

func TestBudgetGuardBlocksUpstreamCallsAndFallsBack(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewClient(config.LLMConfig{
		Provider:      "opencode-go",
		BaseURL:       srv.URL,
		APIKey:        "test-key",
		FastModel:     "deepseek-v4.1-flash",
		FallbackModel: "qwen3.8-flash",
		StrongModel:   "deepseek-v4-pro",
	})
	var scenes []string
	c.SetBudgetGuard(func(_ context.Context, scene string) error {
		scenes = append(scenes, scene)
		return ErrBudgetExceeded
	})

	raw := model.RawItem{SourceName: "reuters", Title: "NVIDIA raises guidance on AI demand", CategoryHint: "finance"}
	scored, toks, err := c.ScoreEvent(context.Background(), raw, "")
	if !errors.Is(err, ErrBudgetExceeded) || toks != 0 || scored.Score <= 0 {
		t.Fatalf("expected heuristic fallback with ErrBudgetExceeded, got score=%d toks=%d err=%v", scored.Score, toks, err)
	}

	_, _, err = c.JudgeDuplicate(context.Background(), scored, raw, []DedupJudgeCandidate{{EventCode: "EVT-1"}})
	if !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded on JudgeDuplicate, got %v", err)
	}

	_, _, err = c.StreamAskWithScene(context.Background(), "translate_article", "sys", "user", nil, func(string) error { return nil })
	if !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded on StreamAskWithScene, got %v", err)
	}

	_, _, err = c.GenerateDailyDigest(context.Background(), "2026-12-18", []model.IntelEvent{{Score: 9, ZhTitle: "test"}}, nil)
	if !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded on GenerateDailyDigest, got %v", err)
	}

	if hits.Load() != 0 {
		t.Fatalf("expected zero upstream HTTP calls when budget guard trips, got %d", hits.Load())
	}
	if len(scenes) != 4 {
		t.Fatalf("expected 4 scene checks, got %v", scenes)
	}
}
