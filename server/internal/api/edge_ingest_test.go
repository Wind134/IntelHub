package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func TestHandleIngestRawEvents(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.APIToken = "secret-edge-token"
	cfg.Server.DBPath = filepath.Join(t.TempDir(), "api.db")

	st, err := store.Open(cfg.Server.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(cfg, st, NewHub(), nil, nil, nil, nil)
	var mu sync.Mutex
	var got []model.RawItem
	srv.SetRawItemIngestor(func(ctx context.Context, items []model.RawItem) {
		mu.Lock()
		got = append(got, items...)
		mu.Unlock()
	})
	h := srv.Handler()

	// 1. Unauthenticated must fail with 401.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/raw-events", bytes.NewBufferString(`{"source_region":"cn","items":[]}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 2. Empty items acts as heartbeat.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/ingest/raw-events", bytes.NewBufferString(`{"source_region":"cn","items":[]}`))
	req.Header.Set("Authorization", "Bearer secret-edge-token")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for heartbeat, got %d: %s", rec.Code, rec.Body.String())
	}
	if !srv.IsEdgeRegionActive("cn", 10*time.Minute) {
		t.Fatalf("expected cn edge region to be active after heartbeat")
	}
	if srv.IsEdgeRegionActive("jp", 10*time.Minute) {
		t.Fatalf("expected jp edge region to be inactive")
	}

	// 3. Valid items are forwarded asynchronously to rawItemIngestor.
	body := `{"source_region":"cn","items":[{"source_name":"36kr","source_type":"rss","external_id":"1","title":"Test CN Item","url":"https://36kr.com/p/1"}]}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/ingest/raw-events", bytes.NewBufferString(body))
	req.Header.Set("Authorization", "Bearer secret-edge-token")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid ingest, got %d: %s", rec.Code, rec.Body.String())
	}
	srv.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0].SourceName != "36kr" {
		t.Fatalf("unexpected ingested items: %+v", got)
	}

	// 4. Payload larger than 1MB returns HTTP 413 cleanly.
	hugeBody := `{"source_region":"cn","items":[{"source_name":"huxiu","title":"big","summary":"` + strings.Repeat("a", (1<<20)+1024) + `"}]}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/ingest/raw-events", bytes.NewBufferString(hugeBody))
	req.Header.Set("Authorization", "Bearer secret-edge-token")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >1MB payload, got %d: %s", rec.Code, rec.Body.String())
	}
}
