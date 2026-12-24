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

// EventSink receives newly created, corroborated, verified, or major-updated events for realtime delivery.
type EventSink interface {
	OnEventCreated(ctx context.Context, ev *model.IntelEvent)
	OnEventVerified(ctx context.Context, ev *model.IntelEvent)
	OnEventCorroborated(ctx context.Context, ev *model.IntelEvent)
	OnEventMajorUpdate(ctx context.Context, ev *model.IntelEvent, updateSummary string)
}

// Engine executes the 5-layer intelligence funnel (Normalize -> Dedup -> Rules -> Score/Enrich -> Route/Verify).
type Engine struct {
	cfg            *config.Config
	store          *store.Store
	rules          *RuleFilter
	scorer         *scorer.Client
	embedder       *scorer.EmbeddingClient
	vecCache       *VectorCache
	enricher       *Enricher
	sink           EventSink
	ingestMu       sync.Mutex
	wg             sync.WaitGroup
	factCheckDelay time.Duration
}

// Wait blocks until background async fact-check goroutines spawned by the engine finish.
func (e *Engine) Wait() {
	e.wg.Wait()
}

func NewEngine(cfg *config.Config, st *store.Store, sc *scorer.Client, en *Enricher, sink EventSink) *Engine {
	embedder := scorer.NewEmbeddingClient(cfg.Filters.SemanticDedup)
	vecCache := NewVectorCache(embedder.Model(), embedder.Dims(), 4000)
	return &Engine{
		cfg:            cfg,
		store:          st,
		rules:          NewRuleFilter(cfg.Filters),
		scorer:         sc,
		embedder:       embedder,
		vecCache:       vecCache,
		enricher:       en,
		sink:           sink,
		factCheckDelay: 35 * time.Second,
	}
}

// Embedder returns the engine's dense embedding client (e.g., to attach usage hooks).
func (e *Engine) Embedder() *scorer.EmbeddingClient {
	return e.embedder
}

// SetEmbedder replaces the embedding client and rebinds the vector cache space (primarily for tests).
func (e *Engine) SetEmbedder(em *scorer.EmbeddingClient) {
	e.ingestMu.Lock()
	defer e.ingestMu.Unlock()
	e.embedder = em
	if em != nil {
		e.vecCache = NewVectorCache(em.Model(), em.Dims(), 4000)
	} else {
		e.vecCache = nil
	}
}

// WarmupVectors loads recent embeddings from SQLite into the in-memory VectorCache at startup.
func (e *Engine) WarmupVectors(ctx context.Context) int {
	if e.vecCache == nil || e.store == nil || !e.cfg.Filters.SemanticDedup.IsEnabled() {
		return 0
	}
	windowHours := e.cfg.Filters.SemanticDedup.WindowHours
	if windowHours <= 0 {
		windowHours = 72
	}
	return e.vecCache.Warmup(ctx, e.store, time.Duration(windowHours)*time.Hour)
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
	simTitle := StripWirePrefix(raw.Title)
	if simTitle == "" {
		simTitle = raw.Title
	}
	simhash := ComputeSimHash64(simTitle + " " + truncateStr(raw.Summary, 240))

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

	// Canonicalize entities & primary topic key for consistent cross-source recall and cooldowns
	scored.Entities = CanonicalizeEntities(scored.Entities)
	scored.PrimaryTopicKey = canonicalizeTopicKey(scored.PrimaryTopicKey)

	nowTS := time.Now().Unix()
	origPublishedAt := raw.PublishedAt
	isStale := raw.PublishedAt > 0 && nowTS-raw.PublishedAt > 48*3600
	if raw.PublishedAt <= 0 || raw.PublishedAt > nowTS+300 {
		raw.PublishedAt = nowTS
	}

	// L4c: Semantic hybrid recall + optional gray-zone LLM adjudication (executed outside ingestMu)
	sdCfg := e.cfg.Filters.SemanticDedup
	var queryVec []float32
	verdict := "NEW"
	var matched *model.IntelEvent
	updateNote := ""
	recallStartTS := time.Now().Unix()

	if sdCfg.IsEnabled() {
		if e.embedder != nil && e.embedder.Enabled() {
			embText := BuildCanonicalEmbeddingText(scored.Category, scored.ZhTitle, scored.Impact, scored.Entities)
			if vec, embTokens, embErr := e.embedder.EmbedText(ctx, embText); embErr != nil {
				log.Printf("[pipeline] embedding warning (%s): %v", raw.SourceName, embErr)
			} else {
				queryVec = vec
				if embTokens > 0 {
					_ = e.store.RecordAPIBudget(ctx, "llm_embedding", 1, int64(embTokens), float64(embTokens)*0.00000005)
				}
			}
		}

		cands := RecallDedupCandidates(ctx, e.store, e.vecCache, queryVec, scored, raw, sdCfg)
		action, directCand, grayCands := ClassifyDedupCandidates(cands, scored, raw, sdCfg)

		switch action {
		case ActionDirectDuplicate:
			if directCand != nil {
				evCopy := directCand.Event
				verdict = "DUPLICATE"
				matched = &evCopy
			}
		case ActionGrayZoneJudge:
			if len(grayCands) > 0 && sdCfg.IsLLMJudgeEnabled() && e.scorer != nil {
				judgeCands := make([]scorer.DedupJudgeCandidate, 0, len(grayCands))
				candByCode := make(map[string]model.IntelEvent, len(grayCands))
				for _, gc := range grayCands {
					judgeCands = append(judgeCands, scorer.DedupJudgeCandidate{
						EventCode:   gc.Event.EventCode,
						ZhTitle:     gc.Event.ZhTitle,
						Impact:      gc.Event.ImpactAnalysis,
						SourceName:  gc.Event.SourceName,
						PublishedAt: gc.Event.PublishedAt,
						CosineSim:   gc.CosineSim,
						HasCosine:   gc.HasCosine,
					})
					candByCode[gc.Event.EventCode] = gc.Event
				}
				jRes, jTokens, jErr := e.scorer.JudgeDuplicate(ctx, scored, raw, judgeCands)
				if jTokens > 0 {
					_ = e.store.RecordAPIBudget(ctx, "llm_dedup_judge", 1, jTokens, float64(jTokens)*0.0000002)
				}
				if jErr != nil {
					log.Printf("[pipeline] dedup judge warning (%s): %v", raw.SourceName, jErr)
				} else if jRes.Verdict == "DUPLICATE" || jRes.Verdict == "UPDATE" {
					if hitEv, ok := candByCode[jRes.MatchedCode]; ok {
						verdict = jRes.Verdict
						matched = &hitEv
						updateNote = jRes.UpdateNote
						// Guard against delayed reprints falsely triggering UPDATE alerts
						if verdict == "UPDATE" && origPublishedAt > 0 && hitEv.PublishedAt > 0 &&
							origPublishedAt < hitEv.PublishedAt-3600 && scored.Score <= hitEv.Score {
							verdict = "DUPLICATE"
							updateNote = ""
						}
					}
				}
			}
		}
	}

	// Serialize concurrency recheck + merge/insert + cooldown under ingestMu via defer.
	out := e.commitIngestLocked(ctx, raw, scored, queryVec, sdCfg, recallStartTS, isStale, verdict, matched, updateNote)
	if out.sinkEvent != nil && e.sink != nil {
		switch out.sinkAction {
		case "created":
			e.sink.OnEventCreated(ctx, out.sinkEvent)
		case "major_update":
			e.sink.OnEventMajorUpdate(ctx, out.sinkEvent, out.updateNote)
		case "corroborated":
			e.sink.OnEventCorroborated(ctx, out.sinkEvent)
		}
	}
	if out.runFactCheck && out.retEvent != nil {
		evCopy := *out.retEvent
		e.wg.Add(1)
		go func(ev model.IntelEvent, q string) {
			defer e.wg.Done()
			e.asyncFactCheck(ctx, ev, q)
		}(evCopy, out.verifyQuery)
	}
	return out.retEvent
}

type ingestOutcome struct {
	retEvent     *model.IntelEvent
	sinkAction   string
	sinkEvent    *model.IntelEvent
	updateNote   string
	runFactCheck bool
	verifyQuery  string
}

func (e *Engine) commitIngestLocked(
	ctx context.Context,
	raw model.RawItem,
	scored model.ScoreResult,
	queryVec []float32,
	sdCfg config.SemanticDedupConfig,
	recallStartTS int64,
	isStale bool,
	verdict string,
	matched *model.IntelEvent,
	updateNote string,
) ingestOutcome {
	e.ingestMu.Lock()
	defer e.ingestMu.Unlock()

	// Concurrency race guard (TOCTOU): catch sibling events inserted while our embedding/LLM judge ran
	if verdict == "NEW" {
		if sdCfg.IsEnabled() {
			if e.vecCache != nil && len(queryVec) > 0 {
				recheckTh := sdCfg.GraySimThreshold + 0.08
				if recheckTh < 0.82 {
					recheckTh = 0.82
				}
				if hits := e.vecCache.SearchSince(queryVec, recallStartTS-2, recheckTh); len(hits) > 0 {
					hit := hits[0]
					if hitEv, gerr := e.store.GetEventByID(ctx, hit.EventID); gerr == nil && hitEv != nil {
						sharedEnts := countSharedEntities(normalizeEntitySet(hitEv.Entities), normalizeEntitySet(scored.Entities))
						titleSim := diceSimilarity(extractSemanticTokens(hitEv.ZhTitle), extractSemanticTokens(scored.ZhTitle))
						if sharedEnts >= 1 || titleSim >= 0.35 || hit.Sim >= 0.90 {
							verdict = "DUPLICATE"
							matched = hitEv
						}
					}
				}
			}
			if verdict == "NEW" {
				if recent, rerr := e.store.ListRecentEventsForDedup(ctx, 15*time.Minute, 50); rerr == nil && len(recent) > 0 {
					if dup := findSimilarEvent(recent, scored, raw); dup != nil {
						evCopy := *dup
						verdict = "DUPLICATE"
						matched = &evCopy
					}
				}
			}
		} else {
			if recent, rerr := e.store.ListRecentEventsForDedup(ctx, 12*time.Hour, 150); rerr == nil && len(recent) > 0 {
				if dup := findSimilarEvent(recent, scored, raw); dup != nil {
					evCopy := *dup
					verdict = "DUPLICATE"
					matched = &evCopy
				}
			}
		}
	}

	if (verdict == "DUPLICATE" || verdict == "UPDATE") && matched != nil {
		if fresh, ferr := e.store.GetEventByID(ctx, matched.ID); ferr == nil && fresh != nil {
			matched = fresh
		}
		log.Printf("[pipeline] semantic %s (%s -> %s) from %s: %s",
			strings.ToLower(verdict), scored.ZhTitle, matched.EventCode, raw.SourceName, raw.Title)

		note := matched.VerificationNote
		noteChanged := false
		if verdict == "UPDATE" {
			if strings.TrimSpace(updateNote) == "" {
				updateNote = scored.ZhTitle
			}
			note, noteChanged = appendProgressNote(matched.VerificationNote, raw.SourceName, updateNote, raw.PublishedAt)
		} else if raw.SourceName != matched.SourceName {
			note, noteChanged = mergeCorroborationNote(matched.VerificationNote, raw.SourceName)
		}

		status := matched.VerificationStatus
		if noteChanged && (status == "none" || status == "" || status == "pending" || status == "unverified") {
			status = "confirmed"
		}

		// Score promotion: upgrade existing event if a corroborating/follow-up report scores higher
		promoteScore := 0
		promotePushStatus := ""
		promotedToPush := false
		if scored.Score > matched.Score {
			promoteScore = scored.Score
			if matched.Score < 8 && scored.Score >= 8 && matched.PushStatus != "pushed" && !isStale {
				cooled := false
				if scored.PrimaryTopicKey != "" {
					cooled, _ = e.store.CheckAndSetCooldown(ctx, scored.PrimaryTopicKey, matched.ID, scored.Score, time.Duration(e.cfg.Filters.CooldownMinutes)*time.Minute)
				}
				if cooled {
					promotePushStatus = "cooled_down"
				} else {
					promotePushStatus = "pushed"
					promotedToPush = true
				}
			}
		}

		mergedEntities := mergeEntityLists(matched.Entities, scored.Entities)
		entitiesChanged := len(mergedEntities) > len(matched.Entities)

		var updated *model.IntelEvent
		if noteChanged || promoteScore > 0 || promotePushStatus != "" || entitiesChanged {
			upd := store.EventMergeUpdate{
				VerificationStatus: status,
				VerificationNote:   note,
				PromoteScore:       promoteScore,
				PromotePushStatus:  promotePushStatus,
			}
			if entitiesChanged {
				upd.AddEntities = mergedEntities
			}
			if u, uerr := e.store.MergeEventUpdate(ctx, matched.ID, upd); uerr == nil && u != nil {
				updated = u
			}
		}

		if updated != nil {
			action := "corroborated"
			if promotedToPush {
				action = "created"
			} else if verdict == "UPDATE" && !isStale && shouldNotifyUpdate(sdCfg.NormalizedUpdateNotifyMode(), scored.Score, updated.Score, updated.PushStatus) {
				action = "major_update"
			}
			return ingestOutcome{
				retEvent:   updated,
				sinkAction: action,
				sinkEvent:  updated,
				updateNote: updateNote,
			}
		}
		return ingestOutcome{retEvent: matched}
	}

	// L5: Severity tiering, stale-item archiving (>48h), & cooldown routing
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
		!isSelfAuthoritativeSource(raw.SourceType, raw.SourceTier) {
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
		log.Printf("[pipeline] insert event failed: %v", err)
		return ingestOutcome{}
	}

	// Persist dense vector and update hot cache while still under ingestMu so concurrent arrivals see it immediately
	if len(queryVec) > 0 && e.embedder != nil {
		if uerr := e.store.UpsertEventEmbedding(ctx, ev.ID, e.embedder.Model(), e.embedder.Dims(), scorer.EncodeFloat32LE(queryVec), ev.CreatedAt); uerr != nil {
			log.Printf("[pipeline] save embedding warning (event=%d): %v", ev.ID, uerr)
		}
		if e.vecCache != nil {
			e.vecCache.Add(ev.ID, ev.CreatedAt, queryVec)
		}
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

	return ingestOutcome{
		retEvent:     ev,
		sinkAction:   "created",
		sinkEvent:    ev,
		runFactCheck: !cooled && verificationStatus == "pending" && e.enricher != nil && e.enricher.Enabled(),
		verifyQuery:  scored.VerifyQuery,
	}
}

func (e *Engine) applyFactCheckLocked(ctx context.Context, eventID int64, rawStatus, rawNote string) (*model.IntelEvent, error) {
	e.ingestMu.Lock()
	defer e.ingestMu.Unlock()

	status, note := rawStatus, rawNote
	if cur, err := e.store.GetEventByID(ctx, eventID); err == nil && cur != nil {
		if cur.VerificationStatus == "confirmed" {
			status = "confirmed"
		}
		note = mergeFactCheckNote(cur.VerificationNote, rawNote)
	}
	return e.store.UpdateEventVerification(ctx, eventID, status, note)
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

	updated, err := e.applyFactCheckLocked(vctx, ev.ID, rawStatus, rawNote)
	if err != nil || updated == nil {
		return
	}
	if e.sink != nil {
		e.sink.OnEventVerified(vctx, updated)
	}
}

func shouldNotifyUpdate(mode string, newScore, mergedScore int, pushStatus string) bool {
	if pushStatus == "cooled_down" || pushStatus == "archived" || pushStatus == "silent_baseline" {
		return false
	}
	switch mode {
	case "silent":
		return false
	case "all":
		return newScore >= 8 || mergedScore >= 8
	default: // major_only
		return newScore >= 9
	}
}

func canonicalizeTopicKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if idx := strings.IndexByte(key, ':'); idx > 0 && idx < len(key)-1 {
		prefix := strings.ToLower(strings.TrimSpace(key[:idx]))
		ent := CanonicalizeEntity(key[idx+1:])
		if ent != "" {
			return prefix + ":" + ent
		}
	}
	return key
}

func mergeEntityLists(existing, incoming []string) []string {
	seen := make(map[string]bool, len(existing)+len(incoming))
	out := make([]string, 0, len(existing)+len(incoming))
	for _, list := range [][]string{existing, incoming} {
		for _, raw := range list {
			c := CanonicalizeEntity(raw)
			if c == "" || seen[c] {
				continue
			}
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func extractFirstToken(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return s
	}
	return fields[0]
}

func isSelfAuthoritativeSource(sourceType, sourceTier string) bool {
	switch sourceType {
	case "status_atom", "cisa_kev", "sec_atom", "nasdaq_halt", "sec_efts_8k", "sec_form4", "hkex_filings", "cninfo_filings", "okx_announcements", "hf_models":
		return true
	case "polymarket_mover", "hn_velocity":
		return false
	}
	return strings.EqualFold(strings.TrimSpace(sourceTier), "primary")
}

func truncateStr(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}
