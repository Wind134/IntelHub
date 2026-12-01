package pipeline

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/scorer"
	"intel-hub/internal/store"
)

// EventSink receives newly created, corroborated, or verified events for realtime delivery.
type EventSink interface {
	OnEventCreated(ctx context.Context, ev *model.IntelEvent)
	OnEventVerified(ctx context.Context, ev *model.IntelEvent)
	OnEventCorroborated(ctx context.Context, ev *model.IntelEvent)
}

// Engine executes the 5-layer intelligence funnel (Normalize -> Dedup -> Rules -> Score/Enrich -> Route/Verify).
type Engine struct {
	cfg            *config.Config
	store          *store.Store
	rules          *RuleFilter
	scorer         *scorer.Client
	enricher       *Enricher
	sink           EventSink
	ingestMu       sync.Mutex
	factCheckDelay time.Duration
}

func NewEngine(cfg *config.Config, st *store.Store, sc *scorer.Client, en *Enricher, sink EventSink) *Engine {
	return &Engine{
		cfg:            cfg,
		store:          st,
		rules:          NewRuleFilter(cfg.Filters),
		scorer:         sc,
		enricher:       en,
		sink:           sink,
		factCheckDelay: 35 * time.Second,
	}
}

// ProcessBatch feeds a slice of raw collector items through the 5-layer funnel.
func (e *Engine) ProcessBatch(ctx context.Context, items []model.RawItem) {
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		e.ProcessOne(ctx, item)
	}
}

// ProcessOne runs a single RawItem through L1-L5. Returns the stored event if persisted.
func (e *Engine) ProcessOne(ctx context.Context, raw model.RawItem) *model.IntelEvent {
	// L1: Normalize text, canonicalize URL, convert Traditional Chinese if flagged.
	raw.Title = CleanText(raw.Title, raw.TraditionalZh)
	raw.Summary = CleanSummaryText(raw.Summary, raw.TraditionalZh)
	raw.URL = CanonicalizeURL(raw.URL)
	if raw.Title == "" {
		return nil
	}

	extID := raw.ExternalID
	if extID == "" {
		extID = raw.URL
	}
	sourceUID := SHA256Hex(raw.SourceName + ":" + extID)
	urlHash := ""
	if raw.URL != "" {
		urlHash = SHA256Hex(raw.URL)
	}
	simhash := ComputeSimHash64(raw.Title + " " + truncateStr(raw.Summary, 240))

	// First-run baseline protection: silently record fingerprints without scoring or alerting.
	if raw.IsBaseline {
		_ = e.store.RecordFingerprintOnly(ctx, sourceUID, urlHash, simhash, raw.Title)
		return nil
	}

	// L2: Exact + 64-bit SimHash dedup
	isDup, _, err := e.store.CheckAndRecordFingerprint(ctx, sourceUID, urlHash, simhash, raw.Title, e.cfg.Filters.SimHashThreshold)
	if err != nil || isDup {
		return nil
	}

	// L3: Zero-cost hard rule filter
	pass, _ := e.rules.Match(raw)
	if !pass {
		return nil
	}

	// Enrich short RSS teasers (<90 runes) from article HTML before AI scoring
	if shouldFetchArticleExcerpt(raw.SourceType, raw.URL, raw.Summary) {
		if excerpt := fetchArticleExcerpt(ctx, raw.URL, raw.TraditionalZh); len([]rune(excerpt)) > len([]rune(raw.Summary))+40 {
			raw.Summary = excerpt
		}
	}

	// L4a: On-demand attribution search if triggered by Finnhub stock price anomaly
	extraContext := ""
	if raw.SourceType == "finnhub_ws" && e.enricher != nil && e.enricher.Enabled() {
		q := extractFirstToken(raw.Title) + " stock breaking news"
		if hits, err := e.enricher.SearchNews(ctx, q); err == nil && len(hits) > 0 {
			var lines []string
			for _, h := range hits {
				lines = append(lines, fmt.Sprintf("- [%s] %s: %s", h.Domain, h.Title, h.Snippet))
			}
			extraContext = strings.Join(lines, "\n")
		}
	}

	// L4b: Fast AI Judge scoring
	scored, tokens, err := e.scorer.ScoreEvent(ctx, raw, extraContext)
	if err != nil {
		log.Printf("[pipeline] scorer warning (%s): %v", raw.SourceName, err)
	}
	if tokens > 0 {
		// Conservative Flash token estimate: ~$0.20 / 1M tokens
		_ = e.store.RecordAPIBudget(ctx, "llm_scorer", 1, tokens, float64(tokens)*0.0000002)
	}

	// Drop low-value noise (<5/10) after fingerprinting so it is neither stored nor re-scored
	if scored.Score < 5 {
		log.Printf("[pipeline] dropped low-score (%d/10) from %s: %s", scored.Score, raw.SourceName, scored.ZhTitle)
		return nil
	}

	// Cross-source semantic corroboration + insert + cooldown serialized under ingestMu.
	e.ingestMu.Lock()
	if recent, err := e.store.ListRecentEventsForDedup(ctx, 12*time.Hour, 150); err == nil && len(recent) > 0 {
		if dup := findSimilarEvent(recent, scored, raw); dup != nil {
			log.Printf("[pipeline] corroborated duplicate story (%s -> %s) from %s: %s",
				scored.ZhTitle, dup.EventCode, raw.SourceName, raw.Title)
			var corroborated *model.IntelEvent
			if raw.SourceName != dup.SourceName {
				if note, changed := mergeCorroborationNote(dup.VerificationNote, raw.SourceName); changed {
					status := dup.VerificationStatus
					if status == "none" || status == "" || status == "pending" || status == "unverified" {
						status = "confirmed"
					}
					if updated, uerr := e.store.UpdateEventVerification(ctx, dup.ID, status, note); uerr == nil && updated != nil {
						corroborated = updated
					}
				}
			}
			e.ingestMu.Unlock()
			if corroborated != nil {
				if e.sink != nil {
					e.sink.OnEventCorroborated(ctx, corroborated)
				}
				return corroborated
			}
			return dup
		}
	}

	// L5: Severity tiering, stale-item archiving (>48h), & cooldown routing
	nowTS := time.Now().Unix()
	isStale := raw.PublishedAt > 0 && nowTS-raw.PublishedAt > 48*3600
	if raw.PublishedAt <= 0 || raw.PublishedAt > nowTS+300 {
		raw.PublishedAt = nowTS
	}

	tier := model.TierFromScore(scored.Score)
	pushStatus := "archived"
	if !isStale {
		if scored.Score >= 8 {
			pushStatus = "pushed"
		} else if scored.Score >= 5 {
			pushStatus = "digested"
		}
	}

	verificationStatus := "none"
	if !isStale && scored.Score >= 9 && e.enricher != nil && e.enricher.Enabled() &&
		raw.SourceType != "status_atom" && raw.SourceType != "cisa_kev" && raw.SourceType != "sec_atom" {
		verificationStatus = "pending"
	}

	ev, err := e.store.InsertEvent(ctx, &model.IntelEvent{
		SourceName:         raw.SourceName,
		Category:           scored.Category,
		RawTitle:           raw.Title,
		ZhTitle:            scored.ZhTitle,
		Summary:            truncateStr(raw.Summary, 1600),
		ImpactAnalysis:     scored.Impact,
		CanonicalURL:       raw.URL,
		Entities:           scored.Entities,
		FollowUps:          scored.FollowUps,
		QuoteSnapshot:      raw.QuoteSnapshot,
		Score:              scored.Score,
		Tier:               tier,
		PushStatus:         pushStatus,
		VerificationStatus: verificationStatus,
		PublishedAt:        raw.PublishedAt,
	})
	if err != nil {
		e.ingestMu.Unlock()
		log.Printf("[pipeline] insert event failed: %v", err)
		return nil
	}

	// Apply 30-minute per-entity cooldown for live P1 push notifications
	cooled := false
	if pushStatus == "pushed" && ev.Score >= 8 && scored.PrimaryTopicKey != "" {
		cooled, _ = e.store.CheckAndSetCooldown(ctx, scored.PrimaryTopicKey, ev.ID, ev.Score, time.Duration(e.cfg.Filters.CooldownMinutes)*time.Minute)
		if cooled {
			ev.PushStatus = "cooled_down"
			_ = e.store.UpdateEventPushStatus(ctx, ev.ID, "cooled_down")
			if ev.VerificationStatus == "pending" {
				ev.VerificationStatus = "none"
				if u, uerr := e.store.UpdateEventVerification(ctx, ev.ID, "none", ""); uerr == nil && u != nil {
					ev = u
				}
			}
		}
	}
	e.ingestMu.Unlock()

	if e.sink != nil {
		e.sink.OnEventCreated(ctx, ev)
	}

	// Async multi-source cross-verification for 9-10 score breaking news
	if !cooled && verificationStatus == "pending" && e.enricher != nil && e.enricher.Enabled() {
		evCopy := *ev
		go e.asyncFactCheck(ctx, evCopy, scored.VerifyQuery)
	}

	return ev
}

func (e *Engine) asyncFactCheck(ctx context.Context, ev model.IntelEvent, verifyQuery string) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[pipeline] factcheck panic: %v", r)
		}
	}()

	if e.factCheckDelay > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(e.factCheckDelay):
		}
	} else if ctx.Err() != nil {
		return
	}

	vctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	query := strings.TrimSpace(verifyQuery)
	if query == "" {
		query = ev.RawTitle
		if len(ev.Entities) > 0 {
			query = strings.Join(ev.Entities, " ") + " " + ev.RawTitle
		}
	}
	rawStatus, rawNote := e.enricher.VerifyBreaking(vctx, truncateStr(query, 120))
	status, note := rawStatus, rawNote

	e.ingestMu.Lock()
	if cur, err := e.store.GetEventByID(vctx, ev.ID); err == nil && cur != nil {
		if cur.VerificationStatus == "confirmed" {
			status = "confirmed"
			switch {
			case strings.TrimSpace(cur.VerificationNote) == "":
				note = rawNote
			case rawStatus == "confirmed" && strings.TrimSpace(rawNote) != "" && !strings.Contains(cur.VerificationNote, rawNote):
				note = strings.TrimRight(strings.TrimSpace(cur.VerificationNote), "；;。") + "；" + rawNote
			default:
				note = cur.VerificationNote
			}
		}
	}
	updated, err := e.store.UpdateEventVerification(vctx, ev.ID, status, note)
	e.ingestMu.Unlock()
	if err != nil || updated == nil {
		return
	}
	if e.sink != nil {
		e.sink.OnEventVerified(vctx, updated)
	}
}

func extractFirstToken(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return s
	}
	return fields[0]
}

func truncateStr(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}
