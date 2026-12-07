package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"intel-hub/internal/model"
)

func TestStoreLifecycleSearchTimelineAndBudget(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test_intel.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// 1. Fingerprint exact + SimHash Hamming distance <= 3 detection
	sim1 := uint64(0x123456789ABCDEF0)
	sim2 := sim1 ^ 0x0000000000000007 // Hamming distance 3 (3 bits flipped)
	dup, _, err := st.CheckAndRecordFingerprint(ctx, "uid1", "url1", sim1, "Nvidia subpoena", 3)
	if err != nil || dup {
		t.Fatalf("first insert should not be dup: dup=%v err=%v", dup, err)
	}
	dup, reason, err := st.CheckAndRecordFingerprint(ctx, "uid2", "url2", sim2, "Nvidia gets DOJ subpoena", 3)
	if err != nil || !dup || reason != "simhash" {
		t.Fatalf("expected simhash dup, got dup=%v reason=%q err=%v", dup, reason, err)
	}

	// 2. Insert historical events & test CJK FTS5 search + Entity timeline
	now := time.Now().Unix()
	ev1, err := st.InsertEvent(ctx, &model.IntelEvent{
		SourceName:     "twitter:walter",
		Category:       "finance",
		RawTitle:       "NVDA drops 6% after DOJ antitrust subpoena",
		ZhTitle:        "英伟达盘后急跌6%：收到反垄断传票",
		Summary:        "美国司法部向英伟达发出反垄断调查传票，影响AI算力芯片供应链。",
		ImpactAnalysis: "短期压制半导体估值，关注台积电联动。",
		CanonicalURL:   "https://example.com/nvda-1",
		Entities:       []string{"NVDA", "TSM", "DOJ"},
		Score:          9,
		PushStatus:     "pushed",
		PublishedAt:    now - 7200,
	})
	if err != nil {
		t.Fatalf("insert ev1: %v", err)
	}
	if ev1.EventCode == "" {
		t.Fatalf("expected generated event code")
	}

	_, err = st.InsertEvent(ctx, &model.IntelEvent{
		SourceName:     "qbitai",
		Category:       "ai",
		RawTitle:       "DeepSeek releases V4 open weights",
		ZhTitle:        "DeepSeek 开源新一代旗舰权重",
		Summary:        "推理成本再降一半，全面支持本地部署。",
		ImpactAnalysis: "利好端侧算力与应用层降本。",
		CanonicalURL:   "https://example.com/ds-1",
		Entities:       []string{"DeepSeek"},
		Score:          7,
		PushStatus:     "digested",
		PublishedAt:    now - 3600,
	})
	if err != nil {
		t.Fatalf("insert ev2: %v", err)
	}

	// Chinese substring search via CJK bigram tokens
	hits, err := st.ListEvents(ctx, model.EventFilter{
		Query: "反垄断 传票",
		Sort:  "relevance",
	})
	if err != nil || len(hits) != 1 || hits[0].EventCode != ev1.EventCode {
		t.Fatalf("expected 1 CJK FTS hit for ev1, got %d err=%v", len(hits), err)
	}

	// Entity timeline
	timeline, err := st.GetEntityTimeline(ctx, "nvda", 0, 0, 10)
	if err != nil || len(timeline) != 1 {
		t.Fatalf("expected 1 entity timeline hit, got %d err=%v", len(timeline), err)
	}

	// Bookmark + note sync
	note := "关键监管节点，持续跟踪"
	updated, err := st.SetBookmark(ctx, ev1.EventCode, true, &note)
	if err != nil || !updated.IsBookmarked || updated.UserNote != note {
		t.Fatalf("bookmark update failed: %+v err=%v", updated, err)
	}

	// Digest queue should contain score 7 event
	pending, err := st.PendingDigestItems(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("expected 1 pending digest item, got %d err=%v", len(pending), err)
	}

	// Budget hard cap circuit breaker
	_ = st.RecordAPIBudget(ctx, "twitterapi_io", 100, 150000, 1.50)
	_ = st.RecordAPIBudget(ctx, "twitterapi_io", 100, 140000, 1.40)
	budget, err := st.GetMonthlyBudget(ctx, 2.80)
	if err != nil || !budget.Tripped || budget.TotalUSD < 2.89 {
		t.Fatalf("expected budget tripped at >=2.80, got %+v err=%v", budget, err)
	}

	// Consistent VACUUM INTO hot backup
	backupPath := filepath.Join(t.TempDir(), "snap.db")
	if err := st.BackupToFile(ctx, backupPath); err != nil {
		t.Fatalf("backup failed: %v", err)
	}

	// Daily LLM token ledger aggregation
	if err := st.RecordLLMUsage(ctx, model.LLMUsageRecord{
		Provider:         "opencode-go",
		Model:            "deepseek-v4.1-flash",
		Scene:            "scoring",
		PromptTokens:     500,
		CompletionTokens: 120,
		TotalTokens:      620,
	}); err != nil {
		t.Fatalf("record llm usage 1: %v", err)
	}
	if err := st.RecordLLMUsage(ctx, model.LLMUsageRecord{
		Provider:         "opencode-go",
		Model:            "deepseek-v4-pro",
		Scene:            "ask_event",
		PromptTokens:     1200,
		CompletionTokens: 400,
		TotalTokens:      1600,
		Estimated:        true,
	}); err != nil {
		t.Fatalf("record llm usage 2: %v", err)
	}
	usage, err := st.GetLLMUsageSummary(ctx)
	if err != nil {
		t.Fatalf("get llm usage summary: %v", err)
	}
	if usage.Today.RequestCount != 2 || usage.Today.TotalTokens != 2220 || usage.Today.EstimatedCount != 1 {
		t.Fatalf("unexpected today usage: %+v", usage.Today)
	}
	if len(usage.Daily7d) != 7 || usage.Daily7d[6].TotalTokens != 2220 {
		t.Fatalf("expected 7 daily buckets ending with 2220, got %+v", usage.Daily7d)
	}
	if len(usage.ByScene) != 2 || len(usage.ByModel) != 2 {
		t.Fatalf("expected 2 scenes & 2 models, got scenes=%+v models=%+v", usage.ByScene, usage.ByModel)
	}

	// Limit clamping: > 200 should cap at 200 (not reset to 50)
	for i := 0; i < 60; i++ {
		_, err := st.InsertEvent(ctx, &model.IntelEvent{
			SourceName:   "test",
			Category:     "ai",
			RawTitle:     "Batch event",
			ZhTitle:      "批量事件",
			CanonicalURL: "",
			Score:        6,
			PushStatus:   "digested",
			PublishedAt:  now - int64(i),
		})
		if err != nil {
			t.Fatalf("insert batch event %d: %v", i, err)
		}
	}
	allOver200, err := st.ListEvents(ctx, model.EventFilter{Limit: 205})
	if err != nil || len(allOver200) != 62 {
		t.Fatalf("expected all 62 events when Limit=205 (clamped to 200), got %d err=%v", len(allOver200), err)
	}

	// Exact-ID digest ack should only acknowledge specified IDs
	pendingAll, err := st.PendingDigestItems(ctx)
	if err != nil || len(pendingAll) < 2 {
		t.Fatalf("expected >= 2 pending digest items, got %d err=%v", len(pendingAll), err)
	}
	acked, err := st.AckDigestEventIDs(ctx, []int64{pendingAll[0].EventID})
	if err != nil || acked != 1 {
		t.Fatalf("expected 1 acked item, got %d err=%v", acked, err)
	}
	remaining, err := st.PendingDigestItems(ctx)
	if err != nil || len(remaining) != len(pendingAll)-1 {
		t.Fatalf("expected %d remaining pending items, got %d err=%v", len(pendingAll)-1, len(remaining), err)
	}

	// Device FCM token dedup on upsert + stale-only pruning
	if err := st.UpsertDevice(ctx, model.ClientDevice{DeviceID: "old-android", Platform: "android", FCMToken: "shared-tok"}); err != nil {
		t.Fatalf("upsert old-android: %v", err)
	}
	if err := st.UpsertDevice(ctx, model.ClientDevice{DeviceID: "new-android", Platform: "android", FCMToken: "shared-tok"}); err != nil {
		t.Fatalf("upsert new-android: %v", err)
	}
	devs, err := st.ListFCMDevices(ctx)
	if err != nil || len(devs) != 1 || devs[0].DeviceID != "new-android" {
		t.Fatalf("expected shared token deduped to new-android only, got %+v err=%v", devs, err)
	}
	if n, err := st.ClearDeviceFCMToken(ctx, "new-android", "wrong-tok"); err != nil || n != 0 {
		t.Fatalf("mismatching stale token should not clear, got n=%d err=%v", n, err)
	}
	if n, err := st.ClearDeviceFCMToken(ctx, "new-android", "shared-tok"); err != nil || n != 1 {
		t.Fatalf("matching stale token should clear 1 row, got n=%d err=%v", n, err)
	}
	devsAfter, err := st.ListFCMDevices(ctx)
	if err != nil || len(devsAfter) != 0 {
		t.Fatalf("expected 0 active fcm devices after clear, got %+v err=%v", devsAfter, err)
	}
}

func TestOpenReadOnlyRejectsWrites(t *testing.T) {
	dir := t.TempDir()
	dbPath := dir + "/ro_test.db"
	rw, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open rw store: %v", err)
	}
	ctx := context.Background()
	if _, err := rw.InsertEvent(ctx, &model.IntelEvent{
		SourceName:  "test",
		Category:    "finance",
		RawTitle:    "RO Check",
		ZhTitle:     "只读测试",
		Score:       7,
		PushStatus:  "pushed",
		PublishedAt: 1700000123,
	}); err != nil {
		t.Fatalf("insert event: %v", err)
	}
	_ = rw.Close()

	ro, err := OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open read-only store: %v", err)
	}
	defer ro.Close()

	if !ro.IsReadOnly() {
		t.Fatalf("expected IsReadOnly()=true")
	}
	latest, err := ro.LatestEventTimestamp(ctx)
	if err != nil || latest != 1700000123 {
		t.Fatalf("expected LatestEventTimestamp=1700000123, got %d err=%v", latest, err)
	}
	if _, err := ro.ReadDB().ExecContext(ctx, `DELETE FROM intel_events`); err == nil {
		t.Fatalf("expected write on read-only connection to fail")
	}
}

func TestSemanticEmbeddingsRecallAndAtomicMergePromotion(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "semantic_test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().Unix()
	ev1, err := st.InsertEvent(ctx, &model.IntelEvent{
		SourceName:     "cls",
		Category:       "finance",
		RawTitle:       "Fed hints rate cut in September",
		ZhTitle:        "美联储暗示九月降息",
		Summary:        "美联储官员释放鸽派信号。",
		ImpactAnalysis: "美债收益率回落，科技股走强。",
		Entities:       []string{"FED"},
		Score:          7,
		PushStatus:     "digested",
		PublishedAt:    now - 1200,
	})
	if err != nil {
		t.Fatalf("insert ev1: %v", err)
	}
	ev2, err := st.InsertEvent(ctx, &model.IntelEvent{
		SourceName:     "ithome",
		Category:       "ai",
		RawTitle:       "OpenAI launches new voice mode",
		ZhTitle:        "OpenAI 发布新版语音模式",
		Summary:        "延迟大幅下降。",
		ImpactAnalysis: "提升实时多模态交互体验。",
		Entities:       []string{"OPENAI"},
		Score:          6,
		PushStatus:     "digested",
		PublishedAt:    now - 600,
	})
	if err != nil {
		t.Fatalf("insert ev2: %v", err)
	}

	// Strict (model, dims) vector space isolation
	blob := make([]byte, 4*2)
	if err := st.UpsertEventEmbedding(ctx, ev1.ID, "qwen3-embedding-8b", 2, blob, now-1200); err != nil {
		t.Fatalf("upsert emb ev1: %v", err)
	}
	if err := st.UpsertEventEmbedding(ctx, ev2.ID, "other-model", 2, blob, now-600); err != nil {
		t.Fatalf("upsert emb ev2: %v", err)
	}
	rows, err := st.ListRecentEmbeddings(ctx, 24*time.Hour, 100, "qwen3-embedding-8b", 2)
	if err != nil || len(rows) != 1 || rows[0].EventID != ev1.ID {
		t.Fatalf("expected only ev1 for (qwen3-embedding-8b, 2), got %+v err=%v", rows, err)
	}
	missing, err := st.ListEventsMissingEmbeddings(ctx, now-3600, "qwen3-embedding-8b", 2, 100)
	if err != nil || len(missing) != 1 || missing[0].ID != ev2.ID {
		t.Fatalf("expected ev2 missing for qwen3-embedding-8b, got %+v err=%v", missing, err)
	}

	// Relaxed FTS5 OR recall + Entity recall
	ftsHits, err := st.SearchCandidateEventsByFTS(ctx, "美联储 九月降息 鲍威尔", now-3600, 5)
	if err != nil || len(ftsHits) == 0 || ftsHits[0].ID != ev1.ID {
		t.Fatalf("expected FTS recall hit ev1, got %+v err=%v", ftsHits, err)
	}
	entHits, err := st.ListRecentEventsByEntities(ctx, []string{"FED", "USD"}, now-3600, 5)
	if err != nil || len(entHits) != 1 || entHits[0].ID != ev1.ID {
		t.Fatalf("expected entity recall hit ev1, got %+v err=%v", entHits, err)
	}

	// MergeEventUpdate: promote score 7 -> 9, clear pending digest_queue entry, and merge new entities
	pendingBefore, _ := st.PendingDigestItems(ctx)
	if len(pendingBefore) != 2 {
		t.Fatalf("expected 2 pending digest items before promotion, got %d", len(pendingBefore))
	}
	promoted, err := st.MergeEventUpdate(ctx, ev1.ID, EventMergeUpdate{
		VerificationStatus: "confirmed",
		VerificationNote:   "多源信息校对印证：另见 reuters 同步报道",
		PromoteScore:       9,
		PromotePushStatus:  "pushed",
		AddEntities:        []string{"FED", "SP500"},
	})
	if err != nil || promoted == nil {
		t.Fatalf("MergeEventUpdate failed: %v", err)
	}
	if promoted.Score != 9 || promoted.Tier != model.TierFromScore(9) || promoted.PushStatus != "pushed" || len(promoted.Entities) != 2 {
		t.Fatalf("unexpected promoted event: %+v", promoted)
	}
	pendingAfter, _ := st.PendingDigestItems(ctx)
	if len(pendingAfter) != 1 || pendingAfter[0].EventID != ev2.ID {
		t.Fatalf("expected ev1 removed from pending digest_queue after promotion, got %+v", pendingAfter)
	}

	// PruneOldEmbeddings removes expired vectors only
	if err := st.UpsertEventEmbedding(ctx, ev2.ID, "qwen3-embedding-8b", 2, blob, now-40*24*3600); err != nil {
		t.Fatalf("upsert old emb: %v", err)
	}
	pruned, err := st.PruneOldEmbeddings(ctx, 30)
	if err != nil || pruned != 1 {
		t.Fatalf("expected 1 pruned old embedding, got %d err=%v", pruned, err)
	}
}
