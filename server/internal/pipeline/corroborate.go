package pipeline

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
	"intel-hub/internal/store"
)

// DedupAction represents the routing decision produced by hybrid recall before optional LLM adjudication.
type DedupAction int

const (
	ActionNew DedupAction = iota
	ActionDirectDuplicate
	ActionGrayZoneJudge
)

// DedupCandidate holds a recalled historical event along with multi-channel similarity signals.
type DedupCandidate struct {
	Event          model.IntelEvent
	CosineSim      float64
	HasCosine      bool
	TitleSim       float64
	CombinedSim    float64
	SharedEntities int
	FTSRank        int // 1-based rank if hit by FTS5 BM25, 0 otherwise
	RRFScore       float64
}

// BuildCanonicalEmbeddingText builds a clean, outlet-agnostic structured string for dense embedding.
func BuildCanonicalEmbeddingText(category, zhTitle, impact string, entities []string) string {
	var sb strings.Builder
	if cat := strings.TrimSpace(category); cat != "" {
		sb.WriteString("[")
		sb.WriteString(cat)
		sb.WriteString("] ")
	}
	sb.WriteString(strings.TrimSpace(zhTitle))
	if imp := strings.TrimSpace(impact); imp != "" {
		sb.WriteString("\n要点：")
		sb.WriteString(truncateStr(imp, 160))
	}
	canonEnts := CanonicalizeEntities(entities)
	if len(canonEnts) > 0 {
		sb.WriteString("\n实体：")
		sb.WriteString(strings.Join(canonEnts, ", "))
	}
	return strings.TrimSpace(sb.String())
}

// RecallDedupCandidates performs 3-way hybrid candidate recall (Vector Cosine + FTS5 BM25 + Canonical Entities)
// merged via Reciprocal Rank Fusion (RRF) over the configured dedup window.
func RecallDedupCandidates(
	ctx context.Context,
	st *store.Store,
	vc *VectorCache,
	queryVec []float32,
	scored model.ScoreResult,
	raw model.RawItem,
	cfg config.SemanticDedupConfig,
) []DedupCandidate {
	if st == nil {
		return nil
	}
	windowHours := cfg.WindowHours
	if windowHours <= 0 {
		windowHours = 72
	}
	cutoffTS := time.Now().Add(-time.Duration(windowHours) * time.Hour).Unix()

	const rrfK = 60.0
	type accum struct {
		ev        *model.IntelEvent
		cosSim    float64
		hasCos    bool
		ftsRank   int
		rrfScore  float64
	}
	byID := make(map[int64]*accum, 24)
	ensure := func(id int64) *accum {
		a, ok := byID[id]
		if !ok {
			a = &accum{}
			byID[id] = a
		}
		return a
	}

	// Channel 1: In-memory dense vector cosine Top-8
	var needFetchIDs []int64
	if vc != nil && len(queryVec) > 0 {
		hits := vc.SearchTopK(queryVec, cutoffTS, 8)
		for rank, h := range hits {
			a := ensure(h.EventID)
			a.cosSim = h.Sim
			a.hasCos = true
			a.rrfScore += 1.0 / (rrfK + float64(rank+1))
			needFetchIDs = append(needFetchIDs, h.EventID)
		}
	}

	// Channel 2: SQLite FTS5 BM25 relaxed OR recall Top-8
	ftsQueryText := strings.TrimSpace(scored.ZhTitle + " " + raw.Title)
	if ftsHits, err := st.SearchCandidateEventsByFTS(ctx, ftsQueryText, cutoffTS, 8); err == nil {
		for rank := range ftsHits {
			ev := ftsHits[rank]
			a := ensure(ev.ID)
			a.ev = &ev
			a.ftsRank = rank + 1
			a.rrfScore += 1.0 / (rrfK + float64(rank+1))
		}
	}

	// Channel 3: Normalized entity timeline recall Top-12
	canonEnts := CanonicalizeEntities(scored.Entities)
	if len(canonEnts) > 0 {
		if entHits, err := st.ListRecentEventsByEntities(ctx, canonEnts, cutoffTS, 12); err == nil {
			for rank := range entHits {
				ev := entHits[rank]
				a := ensure(ev.ID)
				if a.ev == nil {
					a.ev = &ev
				}
				a.rrfScore += 1.0 / (rrfK + float64(rank+1))
			}
		}
	}

	// Hydrate vector-only IDs in one batch query
	var missingIDs []int64
	for _, id := range needFetchIDs {
		if a := byID[id]; a != nil && a.ev == nil {
			missingIDs = append(missingIDs, id)
		}
	}
	if len(missingIDs) > 0 {
		if loaded, err := st.GetEventsByIDs(ctx, missingIDs); err == nil {
			for id, ev := range loaded {
				evCopy := ev
				if a := byID[id]; a != nil {
					a.ev = &evCopy
				}
			}
		}
	}

	// Fallback: if all 3 channels came up empty, fall back to recent chronological slice
	if len(byID) == 0 {
		if recent, err := st.ListRecentEventsForDedup(ctx, time.Duration(windowHours)*time.Hour, 150); err == nil {
			for i := range recent {
				ev := recent[i]
				a := ensure(ev.ID)
				a.ev = &ev
				a.rrfScore += 0.001
			}
		}
	}

	newTitleTokens := extractSemanticTokens(scored.ZhTitle)
	newCombinedTokens := extractSemanticTokens(scored.ZhTitle + " " + scored.Impact)
	newEntSet := normalizeEntitySet(scored.Entities)

	cands := make([]DedupCandidate, 0, len(byID))
	for _, a := range byID {
		if a.ev == nil {
			continue
		}
		titleSim := diceSimilarity(extractSemanticTokens(a.ev.ZhTitle), newTitleTokens)
		combinedSim := diceSimilarity(extractSemanticTokens(a.ev.ZhTitle+" "+a.ev.ImpactAnalysis), newCombinedTokens)
		sharedEnts := countSharedEntities(normalizeEntitySet(a.ev.Entities), newEntSet)
		cands = append(cands, DedupCandidate{
			Event:          *a.ev,
			CosineSim:      a.cosSim,
			HasCosine:      a.hasCos,
			TitleSim:       titleSim,
			CombinedSim:    combinedSim,
			SharedEntities: sharedEnts,
			FTSRank:        a.ftsRank,
			RRFScore:       a.rrfScore,
		})
	}

	var withCos, noCos []DedupCandidate
	for _, c := range cands {
		if c.HasCosine {
			withCos = append(withCos, c)
		} else {
			noCos = append(noCos, c)
		}
	}
	sort.Slice(withCos, func(i, j int) bool {
		if withCos[i].CosineSim != withCos[j].CosineSim {
			return withCos[i].CosineSim > withCos[j].CosineSim
		}
		si := withCos[i].RRFScore + withCos[i].TitleSim*0.5 + withCos[i].CombinedSim*0.3
		sj := withCos[j].RRFScore + withCos[j].TitleSim*0.5 + withCos[j].CombinedSim*0.3
		return si > sj
	})
	sort.Slice(noCos, func(i, j int) bool {
		si := noCos[i].TitleSim*0.6 + noCos[i].CombinedSim*0.3 + float64(noCos[i].SharedEntities)*0.15 + noCos[i].RRFScore
		sj := noCos[j].TitleSim*0.6 + noCos[j].CombinedSim*0.3 + float64(noCos[j].SharedEntities)*0.15 + noCos[j].RRFScore
		return si > sj
	})
	// Dual-track retention: never let dense vector hits evict high-overlap events whose embeddings are missing.
	if len(withCos) == 0 {
		if len(noCos) > 5 {
			noCos = noCos[:5]
		}
		return noCos
	}
	if len(withCos) > 5 {
		withCos = withCos[:5]
	}
	out := make([]DedupCandidate, 0, len(withCos)+3)
	out = append(out, withCos...)
	keptNoCos := 0
	for _, c := range noCos {
		highOverlap := c.SharedEntities >= 2 ||
			c.TitleSim >= 0.40 ||
			(c.SharedEntities >= 1 && (c.CombinedSim >= 0.20 || (c.FTSRank > 0 && c.FTSRank <= 3)))
		if !highOverlap {
			continue
		}
		out = append(out, c)
		keptNoCos++
		if keptNoCos >= 3 {
			break
		}
	}
	return out
}

// BuildEvalCandidate constructs a scored DedupCandidate for offline replay evaluation.
func BuildEvalCandidate(ev model.IntelEvent, cosSim float64, hasCos bool, scored model.ScoreResult) DedupCandidate {
	return DedupCandidate{
		Event:          ev,
		CosineSim:      cosSim,
		HasCosine:      hasCos,
		TitleSim:       diceSimilarity(extractSemanticTokens(ev.ZhTitle), extractSemanticTokens(scored.ZhTitle)),
		CombinedSim:    diceSimilarity(extractSemanticTokens(ev.ZhTitle+" "+ev.ImpactAnalysis), extractSemanticTokens(scored.ZhTitle+" "+scored.Impact)),
		SharedEntities: countSharedEntities(normalizeEntitySet(ev.Entities), normalizeEntitySet(scored.Entities)),
	}
}

// ClassifyDedupCandidates applies tiered thresholds and the Direct-Merge Safety Guard
// to separate high-confidence duplicates, gray-zone LLM adjudication cases, and new stories.
func ClassifyDedupCandidates(
	cands []DedupCandidate,
	scored model.ScoreResult,
	raw model.RawItem,
	cfg config.SemanticDedupConfig,
) (DedupAction, *DedupCandidate, []DedupCandidate) {
	if len(cands) == 0 {
		return ActionNew, nil, nil
	}
	highTh := cfg.HighSimThreshold
	if highTh <= 0 {
		highTh = 0.88
	}
	grayTh := cfg.GraySimThreshold
	if grayTh <= 0 {
		grayTh = 0.75
	}
	newEnts := normalizeEntitySet(scored.Entities)
	cleanRawTitle := strings.ToLower(strings.TrimSpace(StripWirePrefix(raw.Title)))

	// 1. Exact same-source identical title is always a direct duplicate
	for i := range cands {
		cand := &cands[i]
		candRaw := strings.ToLower(strings.TrimSpace(StripWirePrefix(cand.Event.RawTitle)))
		if cand.Event.SourceName == raw.SourceName && cleanRawTitle != "" && candRaw == cleanRawTitle {
			return ActionDirectDuplicate, cand, cands
		}
	}

	var grayList []DedupCandidate
	for i := range cands {
		cand := &cands[i]
		sameCat := cand.Event.Category == scored.Category
		candEnts := normalizeEntitySet(cand.Event.Entities)
		bothHaveEntities := len(newEnts) > 0 && len(candEnts) > 0

		if cand.HasCosine {
			// Direct-Merge Safety Guard: high cosine must also share >=1 canonical entity or lexical overlap
			// so templated headlines with mutually exclusive entities (e.g. OpenAI vs Anthropic) go to gray-zone LLM judge.
			if cand.CosineSim >= highTh {
				safeDirect := cand.SharedEntities >= 1 || cand.TitleSim >= 0.35 || (!bothHaveEntities && cand.CombinedSim >= 0.25)
				if safeDirect {
					return ActionDirectDuplicate, cand, cands
				}
				grayList = append(grayList, *cand)
				continue
			}
			if cand.CosineSim >= grayTh {
				grayList = append(grayList, *cand)
				continue
			}
			// Even below grayTh, keep strong lexical/entity + BM25 overlap in gray zone
			if cand.FTSRank > 0 && cand.FTSRank <= 3 && cand.SharedEntities >= 1 && (cand.TitleSim >= 0.32 || cand.CombinedSim >= 0.26) {
				grayList = append(grayList, *cand)
			}
			continue
		}

		// Graceful fallback when embeddings are unavailable: lexical + normalized entity rules
		if (sameCat && cand.TitleSim >= 0.50) || cand.TitleSim >= 0.58 || (cand.SharedEntities >= 2 && cand.CombinedSim >= 0.28) {
			return ActionDirectDuplicate, cand, cands
		}
		if (cand.SharedEntities >= 1 && cand.CombinedSim >= 0.22) ||
			(cand.TitleSim >= 0.32 && sameCat) ||
			(cand.FTSRank > 0 && cand.FTSRank <= 3 && cand.SharedEntities >= 1) {
			grayList = append(grayList, *cand)
		}
	}

	if len(grayList) > 0 {
		if len(grayList) > 3 {
			grayScore := func(c DedupCandidate) float64 {
				if c.HasCosine {
					return c.CosineSim
				}
				entBonus := float64(c.SharedEntities) * 0.12
				if entBonus > 0.30 {
					entBonus = 0.30
				}
				return c.TitleSim + entBonus + c.CombinedSim*0.2
			}
			sort.Slice(grayList, func(i, j int) bool {
				return grayScore(grayList[i]) > grayScore(grayList[j])
			})
			grayList = grayList[:3]
		}
		return ActionGrayZoneJudge, &grayList[0], grayList
	}
	return ActionNew, nil, nil
}

// findSimilarEvent remains as a fast pure-lexical helper for tests and in-lock microsecond concurrency rechecks.
func findSimilarEvent(recent []model.IntelEvent, scored model.ScoreResult, raw model.RawItem) *model.IntelEvent {
	if len(recent) == 0 {
		return nil
	}
	newTitleTokens := extractSemanticTokens(scored.ZhTitle)
	newCombinedTokens := extractSemanticTokens(scored.ZhTitle + " " + scored.Impact)
	newEntities := normalizeEntitySet(scored.Entities)
	newTopic := strings.ToUpper(strings.TrimSpace(scored.PrimaryTopicKey))
	cleanRaw := strings.ToLower(strings.TrimSpace(StripWirePrefix(raw.Title)))

	var best *model.IntelEvent
	bestScore := 0.0

	for i := range recent {
		cand := &recent[i]
		if cand.SourceName == raw.SourceName && cleanRaw != "" &&
			strings.ToLower(strings.TrimSpace(StripWirePrefix(cand.RawTitle))) == cleanRaw {
			return cand
		}

		titleSim := diceSimilarity(extractSemanticTokens(cand.ZhTitle), newTitleTokens)
		combinedSim := diceSimilarity(extractSemanticTokens(cand.ZhTitle+" "+cand.ImpactAnalysis), newCombinedTokens)
		sharedEnts := countSharedEntities(normalizeEntitySet(cand.Entities), newEntities)

		sameCat := cand.Category == scored.Category
		matched := false
		rank := titleSim

		switch {
		case sameCat && titleSim >= 0.48:
			matched = true
		case titleSim >= 0.56:
			matched = true
		case sharedEnts >= 2 && combinedSim >= 0.24:
			matched = true
			rank = combinedSim + 0.25
		case sharedEnts >= 1 && combinedSim >= 0.38:
			matched = true
			rank = combinedSim + 0.15
		case newTopic != "" && sharedEnts >= 1 && sameCat && combinedSim >= 0.30:
			matched = true
			rank = combinedSim + 0.10
		}

		if matched && rank > bestScore {
			bestScore = rank
			best = cand
		}
	}
	return best
}

// mergeCorroborationNote appends a newly corroborating outlet into verification_note without duplicates or data loss.
func mergeCorroborationNote(existingNote, newSource string) (string, bool) {
	src := strings.TrimSpace(newSource)
	if src == "" {
		return existingNote, false
	}
	if strings.Contains(existingNote, src) {
		return existingNote, false
	}
	trimmed := strings.TrimSpace(existingNote)
	if trimmed == "" {
		return fmt.Sprintf("多源信息校对印证：另见 %s 同步报道（已自动合并去重）", src), true
	}
	return trimNoteLines(fmt.Sprintf("%s；另见 %s 同步报道", strings.TrimRight(trimmed, "；;。"), src)), true
}

// appendProgressNote appends a timestamped substantive UPDATE note while preserving existing notes
// and bounding total progress entries to the latest 5 updates.
func appendProgressNote(existingNote, sourceName, updateSummary string, ts int64) (string, bool) {
	summary := strings.TrimSpace(updateSummary)
	if summary == "" {
		return mergeCorroborationNote(existingNote, sourceName)
	}
	shanghai := time.FixedZone("Asia/Shanghai", 8*3600)
	t := time.Now().In(shanghai)
	if ts > 0 {
		t = time.Unix(ts, 0).In(shanghai)
	}
	entry := fmt.Sprintf("【进展 %s · %s】%s", t.Format("01-02 15:04"), strings.TrimSpace(sourceName), truncateStr(summary, 180))
	if strings.Contains(existingNote, summary) {
		return existingNote, false
	}
	trimmed := strings.TrimSpace(existingNote)
	if trimmed == "" {
		return entry, true
	}
	return trimNoteLines(trimmed + "\n" + entry), true
}

// mergeFactCheckNote safely merges an async fact-check result into an existing note without overwriting
// previously merged corroboration or progress updates, regardless of prior verification status.
func mergeFactCheckNote(existingNote, factCheckNote string) string {
	cur := strings.TrimSpace(existingNote)
	fc := strings.TrimSpace(factCheckNote)
	if fc == "" {
		return cur
	}
	if cur == "" {
		return fc
	}
	if strings.Contains(cur, fc) {
		return cur
	}
	return trimNoteLines(fc + "\n" + cur)
}

// trimNoteLines keeps non-progress lines intact and retains at most the latest 5 progress lines.
func trimNoteLines(note string) string {
	lines := strings.Split(strings.TrimSpace(note), "\n")
	var baseLines []string
	var progLines []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "【进展 ") {
			progLines = append(progLines, l)
		} else {
			baseLines = append(baseLines, l)
		}
	}
	if len(progLines) > 5 {
		progLines = progLines[len(progLines)-5:]
	}
	all := append(baseLines, progLines...)
	return strings.Join(all, "\n")
}

// extractSemanticTokens builds CJK character bigrams and normalized ASCII word/number tokens.
func extractSemanticTokens(s string) map[string]struct{} {
	out := make(map[string]struct{})
	var cjkRun []rune
	var asciiWord []rune

	flushCJK := func() {
		if len(cjkRun) == 1 {
			out[string(cjkRun)] = struct{}{}
		} else if len(cjkRun) >= 2 {
			for i := 0; i < len(cjkRun)-1; i++ {
				out[string(cjkRun[i:i+2])] = struct{}{}
			}
		}
		cjkRun = cjkRun[:0]
	}
	flushASCII := func() {
		if len(asciiWord) >= 2 {
			out[strings.ToLower(string(asciiWord))] = struct{}{}
		}
		asciiWord = asciiWord[:0]
	}

	for _, r := range s {
		switch {
		case r >= 0x4E00 && r <= 0x9FFF:
			flushASCII()
			cjkRun = append(cjkRun, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			asciiWord = append(asciiWord, unicode.ToLower(r))
		default:
			flushCJK()
			flushASCII()
		}
	}
	flushCJK()
	flushASCII()
	return out
}

func diceSimilarity(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	return float64(2*inter) / float64(len(a)+len(b))
}

func normalizeEntitySet(entities []string) map[string]struct{} {
	set := make(map[string]struct{}, len(entities))
	for _, e := range entities {
		norm := CanonicalizeEntity(e)
		if norm != "" {
			set[norm] = struct{}{}
		}
	}
	return set
}

func countSharedEntities(a, b map[string]struct{}) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	n := 0
	for k := range a {
		if _, ok := b[k]; ok {
			n++
		}
	}
	return n
}
