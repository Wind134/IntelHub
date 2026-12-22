package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

func TestFeedPollerRegionalRoutingAndFailover(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>T</title><item><title>Hello</title><link>https://example.com/1</link><guid>g1</guid></item></channel></rss>`))
	}))
	defer ts.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "poller.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cnFeed := config.FeedConfig{Name: "cn-test", Type: "rss", Region: "cn", URL: ts.URL, Enabled: true}
	globalFeed := config.FeedConfig{Name: "global-test", Type: "rss", URL: ts.URL, Enabled: true}

	var received []model.RawItem
	p := NewFeedPoller([]config.FeedConfig{cnFeed, globalFeed}, st, func(ctx context.Context, items []model.RawItem) {
		received = append(received, items...)
	})
	p.httpClient = ts.Client()

	// Edge-only mode for "cn": skips global, fetches cn.
	p.SetRegionMode("cn", true, nil)
	p.pollOnce(context.Background(), globalFeed)
	if hits.Load() != 0 {
		t.Fatalf("onlyLocal=cn should skip global feed, got %d hits", hits.Load())
	}
	p.pollOnce(context.Background(), cnFeed)
	if hits.Load() != 1 || len(received) != 1 {
		t.Fatalf("onlyLocal=cn should fetch cn feed, got hits=%d received=%d", hits.Load(), len(received))
	}

	// Primary mode ("us"): skips cn feed while cn edge is active, fails over when inactive.
	remoteActive := true
	p.SetRegionMode("us", false, func(region string) bool {
		return region == "cn" && remoteActive
	})
	hits.Store(0)
	p.pollOnce(context.Background(), cnFeed)
	if hits.Load() != 0 {
		t.Fatalf("expected active cn edge to skip local cn fetch, got %d hits", hits.Load())
	}
	p.pollOnce(context.Background(), globalFeed)
	if hits.Load() != 1 {
		t.Fatalf("expected global feed to run on us primary, got %d hits", hits.Load())
	}

	remoteActive = false
	hits.Store(0)
	p.pollOnce(context.Background(), cnFeed)
	if hits.Load() != 1 {
		t.Fatalf("expected inactive cn edge to trigger local failover, got %d hits", hits.Load())
	}
}
