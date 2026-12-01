package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/store"
)

// SearchResult is a compact external news hit used for stock anomaly attribution and 9+ fact-checking.
type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
	Domain  string `json:"domain"`
}

// Enricher queries Brave Search News or Tavily on demand (strictly event-driven, $0 within free tier).
type Enricher struct {
	cfg                  config.SearchConfig
	store                *store.Store
	httpClient           *http.Client
	authoritativeDomains []string
	tavilyEndpoint       string
}

func NewEnricher(cfg config.SearchConfig, st *store.Store) *Enricher {
	domains := normalizeAuthoritativeDomains(cfg.AuthoritativeDomains)
	if len(domains) == 0 {
		domains = config.DefaultAuthoritativeDomains()
	}
	return &Enricher{
		cfg:                  cfg,
		store:                st,
		httpClient:           &http.Client{Timeout: 12 * time.Second},
		authoritativeDomains: domains,
		tavilyEndpoint:       "https://api.tavily.com/search",
	}
}

func normalizeAuthoritativeDomains(raw []string) []string {
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		d := strings.ToLower(strings.TrimSpace(item))
		d = strings.TrimPrefix(d, "https://")
		d = strings.TrimPrefix(d, "http://")
		if i := strings.IndexByte(d, '/'); i >= 0 {
			d = d[:i]
		}
		d = strings.TrimPrefix(d, "www.")
		d = strings.TrimSuffix(d, ".")
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

func (e *Enricher) Enabled() bool {
	return strings.TrimSpace(e.cfg.BraveAPIKey) != "" || strings.TrimSpace(e.cfg.TavilyAPIKey) != ""
}

// SearchNews fetches up to 5 recent web/news hits for attribution or multi-source verification.
func (e *Enricher) SearchNews(ctx context.Context, query string) ([]SearchResult, error) {
	if strings.TrimSpace(e.cfg.BraveAPIKey) != "" {
		res, err := e.searchBrave(ctx, query)
		if err == nil && len(res) > 0 {
			if e.store != nil {
				_ = e.store.RecordAPIBudget(ctx, "brave", 1, 1, 0.0)
			}
			return res, nil
		}
	}
	if strings.TrimSpace(e.cfg.TavilyAPIKey) != "" {
		res, err := e.searchTavily(ctx, query)
		if err == nil {
			if e.store != nil {
				_ = e.store.RecordAPIBudget(ctx, "tavily", 1, 1, 0.0)
			}
			return res, nil
		}
		return nil, err
	}
	return nil, nil
}

// VerifyBreaking checks whether authoritative outlets confirm a 9-10 score breaking story.
func (e *Enricher) VerifyBreaking(ctx context.Context, query string) (status string, note string) {
	if !e.Enabled() {
		return "unverified", "未配置 Brave/Tavily 核验密钥，跳过自动多源交叉核验"
	}

	// Stage 1: Tavily targeted search restricted to authoritative whitelist domains (avoids portal noise)
	if strings.TrimSpace(e.cfg.TavilyAPIKey) != "" && len(e.authoritativeDomains) > 0 {
		if targeted, err := e.searchTavilyWithOptions(ctx, query, 5, e.authoritativeDomains); err == nil {
			if e.store != nil {
				_ = e.store.RecordAPIBudget(ctx, "tavily", 1, 1, 0.0)
			}
			if len(targeted) > 0 {
				confirmedDomains, headlines := matchAuthoritativeHits(targeted, e.authoritativeDomains)
				if len(confirmedDomains) > 0 {
					return "confirmed", fmt.Sprintf("已获权威源交叉印证 (%s)：%s", strings.Join(confirmedDomains, ", "), strings.Join(headlines, " | "))
				}
			}
		}
	}

	// Stage 2: Open-web fallback (Brave or unrestricted Tavily)
	hits, err := e.SearchNews(ctx, query)
	if err != nil || len(hits) == 0 {
		return "unverified", "暂未检索到第二权威信源跟进，请注意核实原始出处"
	}

	confirmedDomains, headlines := matchAuthoritativeHits(hits, e.authoritativeDomains)
	if len(confirmedDomains) > 0 {
		return "confirmed", fmt.Sprintf("已获权威源交叉印证 (%s)：%s", strings.Join(confirmedDomains, ", "), strings.Join(headlines, " | "))
	}
	return "unverified", fmt.Sprintf("检索到相关讨论但尚无主流通讯社确认：%s", strings.Join(headlines, " | "))
}

func matchAuthoritativeHits(hits []SearchResult, authoritative []string) ([]string, []string) {
	seen := make(map[string]bool)
	var confirmedDomains []string
	var headlines []string
	for _, h := range hits {
		if auth := matchAuthoritativeDomain(h.Domain, authoritative); auth != "" && !seen[auth] {
			seen[auth] = true
			confirmedDomains = append(confirmedDomains, auth)
		}
		if len(headlines) < 2 {
			headlines = append(headlines, fmt.Sprintf("[%s] %s", h.Domain, h.Title))
		}
	}
	return confirmedDomains, headlines
}

func matchAuthoritativeDomain(domain string, authoritative []string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	for _, auth := range authoritative {
		if d == auth || strings.HasSuffix(d, "."+auth) {
			return auth
		}
	}
	return ""
}

func (e *Enricher) searchBrave(ctx context.Context, query string) ([]SearchResult, error) {
	endpoint := "https://api.search.brave.com/res/v1/news/search?q=" + url.QueryEscape(query) + "&count=5&freshness=pd"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", e.cfg.BraveAPIKey)

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("brave status %d", resp.StatusCode)
	}
	var payload struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128*1024)).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(payload.Results))
	for _, r := range payload.Results {
		out = append(out, SearchResult{
			Title:   r.Title,
			URL:     r.URL,
			Snippet: r.Description,
			Domain:  extractHostname(r.URL),
		})
	}
	return out, nil
}

func (e *Enricher) searchTavily(ctx context.Context, query string) ([]SearchResult, error) {
	return e.searchTavilyWithOptions(ctx, query, 5, nil)
}

func (e *Enricher) searchTavilyWithOptions(ctx context.Context, query string, maxResults int, includeDomains []string) ([]SearchResult, error) {
	if maxResults <= 0 {
		maxResults = 5
	}
	reqPayload := map[string]any{
		"api_key":      e.cfg.TavilyAPIKey,
		"query":        query,
		"topic":        "news",
		"search_depth": "basic",
		"max_results":  maxResults,
	}
	if len(includeDomains) > 0 {
		reqPayload["include_domains"] = includeDomains
	}
	body, _ := json.Marshal(reqPayload)
	endpoint := e.tavilyEndpoint
	if endpoint == "" {
		endpoint = "https://api.tavily.com/search"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("tavily status %d", resp.StatusCode)
	}
	var payload struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128*1024)).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(payload.Results))
	for _, r := range payload.Results {
		out = append(out, SearchResult{
			Title:   r.Title,
			URL:     r.URL,
			Snippet: r.Content,
			Domain:  extractHostname(r.URL),
		})
	}
	return out, nil
}

func extractHostname(rawURL string) string {
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u != nil {
		return u.Hostname()
	}
	return ""
}
