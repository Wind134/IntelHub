package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/scorer"
	"intel-hub/internal/store"
)

type recordingSink struct {
	mu           sync.Mutex
	created      []*model.IntelEvent
	verified     []*model.IntelEvent
	corroborated []*model.IntelEvent
	majorUpdates []struct {
		ev      *model.IntelEvent
		summary string
	}
}

func (s *recordingSink) OnEventCreated(_ context.Context, ev *model.IntelEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *ev
	s.created = append(s.created, &cp)
}

func (s *recordingSink) OnEventVerified(_ context.Context, ev *model.IntelEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *ev
	s.verified = append(s.verified, &cp)
}

func (s *recordingSink) OnEventCorroborated(_ context.Context, ev *model.IntelEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *ev
	s.corroborated = append(s.corroborated, &cp)
}

func (s *recordingSink) OnEventMajorUpdate(_ context.Context, ev *model.IntelEvent, updateSummary string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *ev
	s.majorUpdates = append(s.majorUpdates, struct {
		ev      *model.IntelEvent
		summary string
	}{ev: &cp, summary: updateSummary})
}

func TestWirePrefixAndEntityCanonicalization(t *testing.T) {
	if got := StripWirePrefix("财联社12月7日电，英伟达宣布下一代架构提前量产"); got != "英伟达宣布下一代架构提前量产" {
		t.Fatalf("unexpected stripped wire prefix: %q", got)
	}
	if got := StripWirePrefix("[Breaking] NVIDIA beats Q4 guidance"); got != "NVIDIA beats Q4 guidance" {
		t.Fatalf("unexpected stripped english prefix: %q", got)
	}
	ents := CanonicalizeEntities([]string{"英伟达", "Nvidia", "美联储", "Federal Reserve", "OpenAI"})
	joined := strings.Join(ents, ",")
	if joined != "NVDA,FED,OPENAI" {
		t.Fatalf("unexpected canonical entities: %q", joined)
	}
}

func TestDirectMergeSafetyGuardDemotesMutuallyExclusiveEntities(t *testing.T) {
	sdCfg := config.SemanticDedupConfig{HighSimThreshold: 0.88, GraySimThreshold: 0.72}
	// Templated headline with high cosine (0.91) but mutually exclusive entities (OPENAI vs ANTHROPIC)
	cand := DedupCandidate{
		Event: model.IntelEvent{
			ID:         1,
			EventCode:  "EVT-1",
			SourceName: "techcrunch",
			Category:   "ai",
			ZhTitle:    "OpenAI 宣布下调 API 价格 50%",
			Entities:   []string{"OPENAI"},
		},
		CosineSim:      0.91,
		HasCosine:      true,
		TitleSim:       0.20,
		CombinedSim:    0.20,
		SharedEntities: 0,
	}
	scored := model.ScoreResult{
		Score:    8,
		Category: "ai",
		ZhTitle:  "Anthropic 宣布全面降价",
		Entities: []string{"ANTHROPIC"},
	}
	action, _, gray := ClassifyDedupCandidates([]DedupCandidate{cand}, scored, model.RawItem{SourceName: "reuters", Title: "Anthropic cuts API pricing"}, sdCfg)
	if action != ActionGrayZoneJudge || len(gray) != 1 {
		t.Fatalf("expected safety guard to demote mutually exclusive entities to gray zone, got action=%v gray=%d", action, len(gray))
	}

	// Same entity + high cosine should direct merge without LLM judge
	cand.SharedEntities = 1
	action2, direct, _ := ClassifyDedupCandidates([]DedupCandidate{cand}, scored, model.RawItem{SourceName: "reuters", Title: "OpenAI slashes API pricing"}, sdCfg)
	if action2 != ActionDirectDuplicate || direct == nil {
		t.Fatalf("expected shared entity + high cosine to direct merge, got action=%v", action2)
	}
}

func TestEngineSemanticDedupPromotionMajorUpdateAndFallbacks(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "engine_semantic.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	var mu sync.Mutex
	embedStatus := http.StatusOK
	embedMap := map[string][]float32{
		"nvda_base":   {1.0, 0.0, 0.0, 0.0},
		"nvda_dup":    {0.99, 0.14, 0.0, 0.0}, // cosine ~0.99
		"nvda_update": {0.80, 0.60, 0.0, 0.0}, // cosine 0.80 (gray zone)
		"fed_base":    {0.0, 0.0, 1.0, 0.0},
	}
	var nextScore model.ScoreResult
	var nextJudge scorer.DedupJudgeResult

	embSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		status := embedStatus
		mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		var req struct {
			Input any `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		text, _ := req.Input.(string)
		vec := []float32{0, 0, 0, 1}
		switch {
		case strings.Contains(text, "回落") || strings.Contains(text, "美联储"):
			vec = embedMap["fed_base"]
		case strings.Contains(text, "正式澄清") || strings.Contains(text, "后续细节") || strings.Contains(text, "旧闻重发"):
			vec = embedMap["nvda_update"]
		case strings.Contains(text, "传票副本"):
			vec = embedMap["nvda_dup"]
		case strings.Contains(text, "反垄断传票"):
			vec = embedMap["nvda_base"]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":  []map[string]any{{"index": 0, "embedding": vec}},
			"usage": map[string]any{"prompt_tokens": 12, "total_tokens": 12},
		})
	}))
	defer embSrv.Close()

	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		sc := nextScore
		jg := nextJudge
		mu.Unlock()
		var out any = sc
		if len(req.Messages) > 0 && strings.Contains(req.Messages[0].Content, "事件聚类裁判") {
			out = jg
		}
		b, _ := json.Marshal(out)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": string(b)}}},
			"usage":   map[string]any{"prompt_tokens": 40, "completion_tokens": 20, "total_tokens": 60},
		})
	}))
	defer llmSrv.Close()

	enabled := true
	cfg := &config.Config{
		LLM: config.LLMConfig{
			Provider:  "test",
			BaseURL:   llmSrv.URL,
			APIKey:    "k",
			FastModel: "fast-test",
		},
		Filters: config.FilterConfig{
			SimHashThreshold: 3,
			CooldownMinutes:  30,
			SemanticDedup: config.SemanticDedupConfig{
				Enabled:             &enabled,
				EmbeddingBaseURL:    embSrv.URL,
				EmbeddingAPIKey:     "k",
				EmbeddingModel:      "test-emb",
				EmbeddingDimensions: 4,
				WindowHours:         72,
				HighSimThreshold:    0.88,
				GraySimThreshold:    0.72,
				LLMJudgeEnabled:     &enabled,
				UpdateNotifyMode:    "major_only",
			},
		},
	}

	sink := &recordingSink{}
	llmClient := scorer.NewClient(cfg.LLM)
	engine := NewEngine(cfg, st, llmClient, nil, sink)
	now := time.Now().Unix()

	// 1. First low-score (7) event inserted -> digested (not P1 push)
	mu.Lock()
	nextScore = model.ScoreResult{
		Score:           7,
		Category:        "finance",
		ZhTitle:         "英伟达收到反垄断传票",
		Impact:          "监管机构启动初步问询",
		Entities:        []string{"英伟达", "DOJ"},
		PrimaryTopicKey: "finance:英伟达",
	}
	mu.Unlock()
	ev1 := engine.ProcessOne(ctx, model.RawItem{
		SourceName:  "rss-a",
		ExternalID:  "id-1",
		Title:       "Nvidia receives antitrust subpoena",
		Summary:     "Initial report of DOJ inquiry into AI chip bundling.",
		URL:         "https://example.com/a1",
		PublishedAt: now - 300,
	})
	if ev1 == nil || ev1.Score != 7 || ev1.PushStatus != "digested" {
		t.Fatalf("unexpected ev1: %+v", ev1)
	}
	if len(sink.created) != 1 {
		t.Fatalf("expected 1 OnEventCreated, got %d", len(sink.created))
	}

	// 2. Semantic duplicate from another outlet scoring 8 -> upgrades score 7->8, clears digest_queue, triggers first P1 push!
	mu.Lock()
	nextScore = model.ScoreResult{
		Score:           8,
		Category:        "finance",
		ZhTitle:         "美司法部向英伟达发出传票副本",
		Impact:          "多家媒体确认反垄断调查升级",
		Entities:        []string{"NVIDIA", "DOJ"},
		PrimaryTopicKey: "finance:NVIDIA",
	}
	mu.Unlock()
	ev2 := engine.ProcessOne(ctx, model.RawItem{
		SourceName:  "reuters",
		ExternalID:  "id-2",
		Title:       "DOJ sends formal antitrust subpoena to Nvidia",
		Summary:     "Reuters confirms escalation of inquiry.",
		URL:         "https://example.com/a2",
		PublishedAt: now - 200,
	})
	if ev2 == nil || ev2.ID != ev1.ID || ev2.Score != 8 || ev2.PushStatus != "pushed" {
		t.Fatalf("expected ev2 to merge & promote ev1 to score=8 pushed, got %+v", ev2)
	}
	if len(sink.created) != 2 {
		t.Fatalf("expected score 7->8 promotion to trigger OnEventCreated, got %d", len(sink.created))
	}
	if pending, _ := st.PendingDigestItems(ctx); len(pending) != 0 {
		t.Fatalf("expected promoted event removed from pending digest_queue, got %d", len(pending))
	}

	// 3. Gray-zone UPDATE with score 7 -> silently folded into verification_note, NO major_update alert
	mu.Lock()
	nextScore = model.ScoreResult{
		Score:           7,
		Category:        "finance",
		ZhTitle:         "英伟达传票后续细节曝光",
		Impact:          "调查聚焦算力捆绑销售条款",
		Entities:        []string{"NVDA"},
		PrimaryTopicKey: "finance:NVDA",
	}
	nextJudge = scorer.DedupJudgeResult{
		Verdict:     "UPDATE",
		MatchedCode: ev1.EventCode,
		Reason:      "补充调查范围细节",
		UpdateNote:  "知情人士称调查聚焦算力捆绑条款",
	}
	mu.Unlock()
	ev3 := engine.ProcessOne(ctx, model.RawItem{
		SourceName:  "wsj",
		ExternalID:  "id-3",
		Title:       "WSJ details DOJ focus on AI chip bundling",
		Summary:     "Details on bundling scrutiny.",
		URL:         "https://example.com/a3",
		PublishedAt: now - 100,
	})
	if ev3 == nil || ev3.ID != ev1.ID || !strings.Contains(ev3.VerificationNote, "【进展 ") {
		t.Fatalf("expected silent progress note append on ev1, got %+v", ev3)
	}
	if len(sink.majorUpdates) != 0 || len(sink.corroborated) != 1 {
		t.Fatalf("expected score-7 UPDATE to fire OnEventCorroborated only, got major=%d corrob=%d", len(sink.majorUpdates), len(sink.corroborated))
	}

	// 4. Gray-zone UPDATE with score 9 -> fires OnEventMajorUpdate!
	mu.Lock()
	nextScore = model.ScoreResult{
		Score:           9,
		Category:        "finance",
		ZhTitle:         "英伟达正式澄清尚未收到司法部传票",
		Impact:          "盘后股价迅速反弹 4%",
		Entities:        []string{"NVDA"},
		PrimaryTopicKey: "finance:NVDA",
	}
	nextJudge = scorer.DedupJudgeResult{
		Verdict:     "UPDATE",
		MatchedCode: ev1.EventCode,
		Reason:      "官方辟谣重大反转",
		UpdateNote:  "英伟达正式澄清尚未收到司法部传票，股价盘后反弹",
	}
	mu.Unlock()
	ev4 := engine.ProcessOne(ctx, model.RawItem{
		SourceName:  "bloomberg",
		ExternalID:  "id-4",
		Title:       "Nvidia officially says it has not been subpoenaed by DOJ",
		Summary:     "Stock rebounds 4% after hours following company statement.",
		URL:         "https://example.com/a4",
		PublishedAt: now - 50,
	})
	if ev4 == nil || ev4.ID != ev1.ID || ev4.Score != 9 {
		t.Fatalf("expected major update to upgrade ev1 to score 9, got %+v", ev4)
	}
	if len(sink.majorUpdates) != 1 || !strings.Contains(sink.majorUpdates[0].summary, "正式澄清") {
		t.Fatalf("expected 1 OnEventMajorUpdate, got %+v", sink.majorUpdates)
	}

	// 5. Time-reversal guardrail: stale reprint (>1h older than matched) judged UPDATE must NOT trigger major alert
	mu.Lock()
	nextScore = model.ScoreResult{
		Score:           9,
		Category:        "finance",
		ZhTitle:         "旧闻重发：英伟达反垄断传票早报",
		Impact:          "转载早间报道",
		Entities:        []string{"NVDA"},
		PrimaryTopicKey: "finance:NVDA",
	}
	nextJudge = scorer.DedupJudgeResult{
		Verdict:     "UPDATE",
		MatchedCode: ev1.EventCode,
		Reason:      "早间报道",
		UpdateNote:  "不应触发重大进展推送",
	}
	mu.Unlock()
	_ = engine.ProcessOne(ctx, model.RawItem{
		SourceName:  "portal-late",
		ExternalID:  "id-5",
		Title:       "Old morning digest about Nvidia DOJ inquiry",
		Summary:     "Delayed reprint.",
		URL:         "https://example.com/a5",
		PublishedAt: ev1.PublishedAt - 7200,
	})
	if len(sink.majorUpdates) != 1 {
		t.Fatalf("time-reversal guardrail should suppress UPDATE alert on older reprint, got %d majorUpdates", len(sink.majorUpdates))
	}

	// 6. Embedding outage graceful fallback: HTTP 500 should not fail ingestion of a distinct story
	mu.Lock()
	embedStatus = http.StatusInternalServerError
	nextScore = model.ScoreResult{
		Score:           8,
		Category:        "finance",
		ZhTitle:         "美联储意外宣布紧急降息 50 基点",
		Impact:          "美债收益率大幅回落",
		Entities:        []string{"FED"},
		PrimaryTopicKey: "finance:FED",
	}
	mu.Unlock()
	evFed := engine.ProcessOne(ctx, model.RawItem{
		SourceName:  "reuters",
		ExternalID:  "id-6",
		Title:       "Federal Reserve announces emergency 50bps rate cut",
		Summary:     "Unexpected inter-meeting move sends yields lower.",
		URL:         "https://example.com/a6",
		PublishedAt: now,
	})
	if evFed == nil || evFed.ID == ev1.ID || evFed.ZhTitle != "美联储意外宣布紧急降息 50 基点" {
		t.Fatalf("expected graceful fallback insert during embedding outage, got %+v", evFed)
	}
}

func TestAsyncFactCheckLosslessMerge(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "factcheck_test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Mock Tavily returning portal-only unverified result
	tavilySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			IncludeDomains []string `json:"include_domains"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.IncludeDomains) > 0 {
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"title": "门户消息", "url": "https://news.qq.com/1", "content": "..."},
			},
		})
	}))
	defer tavilySrv.Close()

	ev, err := st.InsertEvent(ctx, &model.IntelEvent{
		SourceName:         "cls",
		Category:           "finance",
		RawTitle:           "Breaking test",
		ZhTitle:            "突发测试",
		Score:              9,
		PushStatus:         "pushed",
		VerificationStatus: "pending",
		VerificationNote:   "【进展 12-07 15:00 · bloomberg】已写入的进展不应被覆盖",
		PublishedAt:        time.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}

	en := NewEnricher(config.SearchConfig{TavilyAPIKey: "tvly-test"}, st)
	en.tavilyEndpoint = tavilySrv.URL
	cfg := &config.Config{}
	sink := &recordingSink{}
	engine := NewEngine(cfg, st, nil, en, sink)
	engine.factCheckDelay = 0

	engine.asyncFactCheck(ctx, *ev, "breaking test query")

	after, err := st.GetEventByID(ctx, ev.ID)
	if err != nil {
		t.Fatalf("get event after factcheck: %v", err)
	}
	if !strings.Contains(after.VerificationNote, "已写入的进展不应被覆盖") || !strings.Contains(after.VerificationNote, "检索到相关讨论") {
		t.Fatalf("expected lossless merge of fact-check note and existing progress note, got %q", after.VerificationNote)
	}
}

func TestRecallAndProcessMissingEmbeddingCandidateNotEvicted(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "missing_emb_dedup.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().Unix()
	vc := NewVectorCache("test-emb", 4, 100)

	// Seed 6 unrelated events WITH dense vectors so they would previously fill [:5] and evict no-vec matches.
	for i := 0; i < 6; i++ {
		ev, err := st.InsertEvent(ctx, &model.IntelEvent{
			EventCode:   fmt.Sprintf("EVT-UNREL-%d", i),
			SourceName:  "rss-x",
			Category:    "world",
			RawTitle:    fmt.Sprintf("Unrelated story %d", i),
			ZhTitle:     fmt.Sprintf("毫不相关的海外报道 %d", i),
			Entities:    []string{fmt.Sprintf("OTHER_%d", i)},
			Score:       7,
			PushStatus:  "digested",
			PublishedAt: now - int64(600+i*10),
		})
		if err != nil {
			t.Fatal(err)
		}
		vc.Add(ev.ID, now-600, scorer.NormalizeL2([]float32{0.9, float32(i) * 0.05, 0, 0}))
	}

	// Seed the real duplicate candidate WITHOUT any vector (simulating transient embedding timeout).
	target, err := st.InsertEvent(ctx, &model.IntelEvent{
		EventCode:      "EVT-TARGET-8335",
		SourceName:     "wscn-global",
		Category:       "bigtech",
		RawTitle:       "字节跳动前AI负责人吴永辉将离开公司。（The Information）",
		ZhTitle:        "字节前AI负责人吴永辉将离职",
		ImpactAnalysis: "字节跳动前AI负责人吴永辉将离开公司。",
		Entities:       []string{"BYTEDANCE", "吴永辉", "SEED"},
		Score:          7,
		PushStatus:     "digested",
		PublishedAt:    now - 300,
	})
	if err != nil {
		t.Fatal(err)
	}

	enabled := true
	sdCfg := config.SemanticDedupConfig{
		Enabled:          &enabled,
		WindowHours:      72,
		HighSimThreshold: 0.88,
		GraySimThreshold: 0.75,
		LLMJudgeEnabled:  &enabled,
	}
	incomingScore := model.ScoreResult{
		Score:           8,
		Category:        "ai",
		ZhTitle:         "字节AI负责人吴永辉将离职，Seed交梁汝波",
		Impact:          "吴永辉即将离开字节跳动，Seed由梁汝波接手",
		Entities:        []string{"BYTEDANCE", "SEED", "吴永辉", "梁汝波"},
		PrimaryTopicKey: "ai:BYTEDANCE",
	}
	incomingRaw := model.RawItem{
		SourceName:  "wscn-global",
		ExternalID:  "wscn:3220465",
		Title:       "知情人士：吴永辉即将因“个人原因”离开字节跳动",
		Summary:     "两周前卸任字节跳动AI部门负责人的吴永辉即将离职。",
		URL:         "https://wallstreetcn.com/livenews/3220465",
		PublishedAt: now,
	}
	queryVec := scorer.NormalizeL2([]float32{1, 0, 0, 0})

	cands := RecallDedupCandidates(ctx, st, vc, queryVec, incomingScore, incomingRaw, sdCfg)
	foundTarget := false
	for _, c := range cands {
		if c.Event.ID == target.ID {
			foundTarget = true
			if c.HasCosine {
				t.Fatalf("expected target candidate to have HasCosine=false")
			}
		}
	}
	if !foundTarget {
		t.Fatalf("expected missing-embedding candidate %s to be retained alongside vector hits, got %d cands", target.EventCode, len(cands))
	}

	// Full ProcessOne end-to-end: should merge into target and upgrade score 7->8 instead of inserting a duplicate.
	embSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":  []map[string]any{{"index": 0, "embedding": []float32{1, 0, 0, 0}}},
			"usage": map[string]any{"total_tokens": 10},
		})
	}))
	defer embSrv.Close()
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(incomingScore)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": string(b)}}},
			"usage":   map[string]any{"total_tokens": 20},
		})
	}))
	defer llmSrv.Close()

	cfg := &config.Config{
		LLM: config.LLMConfig{Provider: "test", BaseURL: llmSrv.URL, APIKey: "k", FastModel: "fast-test"},
		Filters: config.FilterConfig{
			SimHashThreshold: 3,
			CooldownMinutes:  30,
			SemanticDedup: config.SemanticDedupConfig{
				Enabled:             &enabled,
				EmbeddingBaseURL:    embSrv.URL,
				EmbeddingAPIKey:     "k",
				EmbeddingModel:      "test-emb",
				EmbeddingDimensions: 4,
				WindowHours:         72,
				HighSimThreshold:    0.88,
				GraySimThreshold:    0.75,
				LLMJudgeEnabled:     &enabled,
			},
		},
	}
	sink := &recordingSink{}
	engine := NewEngine(cfg, st, scorer.NewClient(cfg.LLM), nil, sink)
	for i := 1; i <= 6; i++ {
		engine.vecCache.Add(int64(i), now-600, scorer.NormalizeL2([]float32{0.9, float32(i) * 0.05, 0, 0}))
	}
	merged := engine.ProcessOne(ctx, incomingRaw)
	if merged == nil || merged.ID != target.ID || merged.Score != 8 {
		t.Fatalf("expected incoming event to merge into %d (score 8), got %+v", target.ID, merged)
	}
}
