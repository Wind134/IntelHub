package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFeedConfigEffectiveRegion(t *testing.T) {
	cases := []struct {
		name string
		feed FeedConfig
		want string
	}{
		{"explicit override", FeedConfig{Region: "JP", URL: "https://36kr.com/feed"}, "jp"},
		{"cninfo type", FeedConfig{Type: "cninfo_filings"}, "cn"},
		{"cls type", FeedConfig{Type: "cls_telegraph"}, "cn"},
		{"wscn type", FeedConfig{Type: "wscn_lives"}, "cn"},
		{"dot cn host", FeedConfig{Type: "rss", URL: "https://www.infoq.cn/feed"}, "cn"},
		{"geekpark host", FeedConfig{Type: "rss", URL: "https://www.geekpark.net/rss"}, "cn"},
		{"tmtpost host", FeedConfig{Type: "rss", URL: "https://www.tmtpost.com/rss.xml"}, "cn"},
		{"awtmt host", FeedConfig{Type: "rss", URL: "https://api-one-wscn.awtmt.com/apiv1/content/lives"}, "cn"},
		{"spoofed suffix", FeedConfig{Type: "rss", URL: "https://geekpark.net.evil.com/rss"}, "global"},
		{"hkex global", FeedConfig{Type: "hkex_filings", URL: "https://www1.hkexnews.hk/search/titleSearchServlet.do"}, "global"},
		{"sec global", FeedConfig{Type: "sec_atom", URL: "https://www.sec.gov/cgi-bin/browse-edgar"}, "global"},
		{"techcrunch global", FeedConfig{Type: "rss", URL: "https://techcrunch.com/feed/"}, "global"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.feed.EffectiveRegion(); got != tc.want {
				t.Fatalf("EffectiveRegion() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEdgeConfigDefaultsAndEnv(t *testing.T) {
	t.Setenv("INTEL_HUB_URL", "https://hub.example.com")
	t.Setenv("INTEL_HUB_API_TOKEN", "edge-tok-123")
	t.Setenv("INTEL_EDGE_STATE_DB", "~/custom/edge.db")
	t.Setenv("INTEL_REGION", "cn")

	tmp := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(tmp, []byte("server:\n  api_token: server-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NormalizedRegion() != "cn" {
		t.Fatalf("NormalizedRegion = %q, want cn", cfg.NormalizedRegion())
	}
	if cfg.Edge.HubURL != "https://hub.example.com" {
		t.Fatalf("Edge.HubURL = %q", cfg.Edge.HubURL)
	}
	if cfg.Edge.APIToken != "edge-tok-123" {
		t.Fatalf("Edge.APIToken = %q", cfg.Edge.APIToken)
	}
	if !cfg.Edge.IsCNETFEnabled() || !cfg.Edge.IsFeedsEnabled() {
		t.Fatalf("expected edge toggles to default true")
	}
	if cfg.Edge.HeartbeatSec != 120 {
		t.Fatalf("HeartbeatSec = %d, want 120", cfg.Edge.HeartbeatSec)
	}
	if filepath.Base(cfg.Edge.StateDBPath) != "edge.db" {
		t.Fatalf("StateDBPath = %q, want expanded edge.db", cfg.Edge.StateDBPath)
	}
}
