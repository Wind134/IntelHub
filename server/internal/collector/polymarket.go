package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

const (
	defaultPolymarketURL       = "https://gamma-api.polymarket.com/markets?active=true&closed=false&limit=60&order=volume24hr&ascending=false"
	defaultPolymarketMinVolume = 250000.0
	defaultPolymarketMinDelta  = 12.0 // percentage points (e.g. 34% -> 46%)
	defaultPolymarketWindowMin = 15
	polymarketCooldown         = 60 * time.Minute
)

var polymarketExcludedKeywords = []string{
	// Sports leagues & tournaments
	"nba", "nfl", "nhl", "mlb", "mls", "ncaa", "ufc", "mma", "wwe", "pga", "atp", "wta", "f1 ", "formula 1",
	"premier league", "epl", "champions league", "la liga", "serie a", "bundesliga", "ligue 1", "europa league",
	"world cup", "super bowl", "stanley cup", "world series", "march madness", "olympics", "tennis", "boxing",
	"cricket", "golf", "nascar", "motorsport", "soccer", "football", "basketball", "baseball", "hockey", "rugby",
	"esports", "dota", "league of legends", "valorant", "counter-strike", "cs2", "overwatch", "lol-worlds",
	// Entertainment / pop culture noise
	"oscar", "oscars", "grammy", "emmy", "golden globe", "eurovision", "bachelor", "survivor", "big brother",
	"box office", "spotify", "billboard", "taylor swift", "kardashian", "mrbeast", "gta vi", "gta 6",
}

type polymarketSample struct {
	ts   time.Time
	prob float64 // 0..100 percentage
}

type polymarketTracker struct {
	mu       sync.Mutex
	history  map[string][]polymarketSample
	cooldown map[string]time.Time
}

func newPolymarketTracker() *polymarketTracker {
	return &polymarketTracker{
		history:  make(map[string][]polymarketSample),
		cooldown: make(map[string]time.Time),
	}
}

type polymarketMarket struct {
	ID            string            `json:"id"`
	Slug          string            `json:"slug"`
	Question      string            `json:"question"`
	Outcomes      string            `json:"outcomes"`
	OutcomePrices string            `json:"outcomePrices"`
	Volume24hr    float64           `json:"volume24hr"`
	Category      string            `json:"category"`
	Events        []polymarketEvent `json:"events"`
}

type polymarketEvent struct {
	Slug       string `json:"slug"`
	Title      string `json:"title"`
	Category   string `json:"category"`
	SeriesSlug string `json:"seriesSlug"`
}

func (p *FeedPoller) fetchPolymarketMovers(ctx context.Context, feed config.FeedConfig) ([]model.RawItem, error) {
	endpoint := strings.TrimSpace(feed.URL)
	if endpoint == "" {
		endpoint = defaultPolymarketURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", p.effectiveUserAgent(feed))
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("polymarket http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 6*1024*1024))
	if err != nil {
		return nil, err
	}
	return p.polymarket.evaluateJSON(body, feed, time.Now())
}

func (t *polymarketTracker) evaluateJSON(body []byte, feed config.FeedConfig, now time.Time) ([]model.RawItem, error) {
	var markets []polymarketMarket
	if err := json.Unmarshal(body, &markets); err != nil {
		return nil, fmt.Errorf("parse polymarket json: %w", err)
	}

	minVol := feed.MinVolumeUSD
	if minVol <= 0 {
		minVol = defaultPolymarketMinVolume
	}
	minDelta := feed.MinDeltaPct
	if minDelta <= 0 {
		minDelta = defaultPolymarketMinDelta
	}
	windowMin := feed.WindowMin
	if windowMin <= 0 {
		windowMin = defaultPolymarketWindowMin
	}
	window := time.Duration(windowMin) * time.Minute
	cat := defaultCategory(feed.Category, "world")

	t.mu.Lock()
	defer t.mu.Unlock()

	var out []model.RawItem
	seenIDs := make(map[string]bool, len(markets))
	for _, m := range markets {
		id := strings.TrimSpace(m.ID)
		if id == "" || m.Volume24hr < minVol {
			continue
		}
		if isExcludedPolymarket(m) {
			continue
		}
		outcomeName, probPct, ok := parsePrimaryOutcomeProb(m.Outcomes, m.OutcomePrices)
		if !ok {
			continue
		}
		seenIDs[id] = true

		// Retain samples strictly within sliding window.
		cutoff := now.Add(-window)
		hist := t.history[id]
		kept := hist[:0]
		for _, s := range hist {
			if !s.ts.Before(cutoff) {
				kept = append(kept, s)
			}
		}

		// Find the oldest sample inside the window as the baseline reference.
		var baseSample *polymarketSample
		if len(kept) > 0 {
			s := kept[0]
			baseSample = &s
		}
		kept = append(kept, polymarketSample{ts: now, prob: probPct})
		t.history[id] = kept

		if baseSample == nil {
			continue
		}
		delta := probPct - baseSample.prob
		if math.Abs(delta) < minDelta {
			continue
		}
		if lastAlert, ok := t.cooldown[id]; ok && now.Sub(lastAlert) < polymarketCooldown {
			continue
		}
		t.cooldown[id] = now

		dirWord := "飙升"
		sign := "+"
		if delta < 0 {
			dirWord = "骤降"
			sign = ""
		}
		eventSlug := m.Slug
		eventTitle := m.Question
		if len(m.Events) > 0 {
			if s := strings.TrimSpace(m.Events[0].Slug); s != "" {
				eventSlug = s
			}
			if strings.TrimSpace(eventTitle) == "" {
				eventTitle = m.Events[0].Title
			}
		}
		link := fmt.Sprintf("https://polymarket.com/event/%s?market=%s&ts=%d", eventSlug, id, now.Unix()/60)
		volStr := formatUSDCompact(m.Volume24hr)

		out = append(out, model.RawItem{
			SourceName:       feedSourceName(feed),
			SourceType:       "polymarket_mover",
			SourceTier:       feedSourceTier(feed),
			ExternalID:       fmt.Sprintf("poly:%s:%d", id, now.Unix()/3600),
			Title:            fmt.Sprintf("[Polymarket异动] %s（%s）%d分钟内由 %.1f%% %s至 %.1f%% (%s%.1fpp)", strings.TrimSpace(eventTitle), outcomeName, windowMin, baseSample.prob, dirWord, probPct, sign, delta),
			Summary:          fmt.Sprintf("预测市场真金白银赔率剧烈跳变：\n盘口: %s\n选项: %s | 概率变化: %.1f%% -> %.1f%% (%s%.1f 个百分点 / %d分钟)\n24h 成交量: %s", strings.TrimSpace(m.Question), outcomeName, baseSample.prob, probPct, sign, delta, windowMin, volStr),
			URL:              link,
			PublishedAt:      now.Unix(),
			CategoryHint:     cat,
			BypassRuleFilter: true,
		})
	}

	// Prune stale market histories & expired cooldowns to keep memory bounded.
	staleCutoff := now.Add(-2 * window)
	for id, hist := range t.history {
		if !seenIDs[id] && (len(hist) == 0 || hist[len(hist)-1].ts.Before(staleCutoff)) {
			delete(t.history, id)
		}
	}
	for id, ts := range t.cooldown {
		if now.Sub(ts) >= polymarketCooldown {
			delete(t.cooldown, id)
		}
	}

	return out, nil
}

func isExcludedPolymarket(m polymarketMarket) bool {
	var parts []string
	parts = append(parts, m.Slug, m.Question, m.Category)
	for _, ev := range m.Events {
		parts = append(parts, ev.Slug, ev.Title, ev.Category, ev.SeriesSlug)
	}
	combined := strings.ToLower(strings.Join(parts, " "))
	// Pad with spaces so short league tokens like "nba" don't false-match inside words.
	padded := " " + strings.NewReplacer("-", " ", "_", " ", ":", " ", "/", " ", ".", " ").Replace(combined) + " "
	for _, kw := range polymarketExcludedKeywords {
		if strings.Contains(kw, " ") {
			if strings.Contains(padded, " "+kw+" ") || strings.Contains(combined, kw) {
				return true
			}
		} else if len(kw) <= 4 {
			if strings.Contains(padded, " "+kw+" ") {
				return true
			}
		} else if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

func parsePrimaryOutcomeProb(outcomesRaw, pricesRaw string) (string, float64, bool) {
	var outcomes []string
	var prices []string
	if err := json.Unmarshal([]byte(outcomesRaw), &outcomes); err != nil || len(outcomes) == 0 {
		return "", 0, false
	}
	if err := json.Unmarshal([]byte(pricesRaw), &prices); err != nil || len(prices) == 0 {
		return "", 0, false
	}
	p, err := strconv.ParseFloat(strings.TrimSpace(prices[0]), 64)
	if err != nil || math.IsNaN(p) || p < 0 || p > 1.001 {
		return "", 0, false
	}
	return strings.TrimSpace(outcomes[0]), p * 100.0, true
}

func formatUSDCompact(v float64) string {
	switch {
	case v >= 1e6:
		return fmt.Sprintf("$%.2fM", v/1e6)
	case v >= 1e3:
		return fmt.Sprintf("$%.0fK", v/1e3)
	default:
		return fmt.Sprintf("$%.0f", v)
	}
}
