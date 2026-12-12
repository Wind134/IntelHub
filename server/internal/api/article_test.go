package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func TestArticleImageSigningAndCacheRoundTrip(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	defer st.Close()

	ev := &model.IntelEvent{
		EventCode:    "EVT-TEST-ART-001",
		SourceName:   "test",
		Category:     "ai",
		RawTitle:     "Test Article",
		ZhTitle:      "测试原文缓存",
		Summary:      "简短摘要",
		CanonicalURL: "https://example.com/post/1",
		Score:        8,
		Tier:         "P1_HIGH",
		PublishedAt:  1765500000,
		CreatedAt:    1765500000,
	}
	inserted, err := st.InsertEvent(context.Background(), ev)
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	id := inserted.ID
	ev.ID = id

	srv := NewServer(&config.Config{}, st, NewHub(), nil, nil, nil, nil)

	art := &model.EventArticle{
		EventID:      id,
		EventCode:    ev.EventCode,
		CanonicalURL: ev.CanonicalURL,
		Status:       "ok",
		Title:        "Test Article",
		Language:     "en",
		ContentMD:    "Intro text.\n\n![chart](https://img.example.com/a.png)\n\nEnding text.",
		Images:       []string{"https://img.example.com/a.png"},
		CharCount:    420,
	}
	if err := st.UpsertEventArticle(context.Background(), art); err != nil {
		t.Fatalf("upsert article: %v", err)
	}
	if err := st.SaveArticleTranslation(context.Background(), id, "导语。\n\n![图表](https://img.example.com/a.png)\n\n结语。"); err != nil {
		t.Fatalf("save translation: %v", err)
	}

	got, err := st.GetEventArticle(context.Background(), id)
	if err != nil || got == nil {
		t.Fatalf("get article failed: %v", err)
	}
	if !got.Cached || !strings.Contains(got.TranslatedMD, "导语") {
		t.Fatalf("unexpected cached article: %+v", got)
	}

	rewritten := srv.rewriteArticleForClient(got)
	if !strings.Contains(rewritten.ContentMD, "/api/v1/article-image?") || !strings.Contains(rewritten.ContentMD, "sig=") {
		t.Fatalf("expected signed proxy url in markdown, got:\n%s", rewritten.ContentMD)
	}
	if !strings.Contains(rewritten.TranslatedMD, "/api/v1/article-image?") {
		t.Fatalf("expected signed proxy url in translated markdown, got:\n%s", rewritten.TranslatedMD)
	}

	// Reject tampered signature on image proxy endpoint
	req := httptest.NewRequest(http.MethodGet, "/api/v1/article-image?url=https://img.example.com/a.png&exp=9999999999&sig=tampered", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for invalid image signature, got %d", rec.Code)
	}
}
