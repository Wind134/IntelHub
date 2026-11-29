package pipeline

import (
	"fmt"
	"strings"
	"unicode"

	"intel-hub/internal/model"
)

// findSimilarEvent checks recent stored events (post-AI scoring, unified into Simplified Chinese)
// to catch cross-language or rewritten duplicates of the same story so alerts fire only once.
func findSimilarEvent(recent []model.IntelEvent, scored model.ScoreResult, raw model.RawItem) *model.IntelEvent {
	if len(recent) == 0 {
		return nil
	}
	newTitleTokens := extractSemanticTokens(scored.ZhTitle)
	newCombinedTokens := extractSemanticTokens(scored.ZhTitle + " " + scored.Impact)
	newEntities := normalizeEntitySet(scored.Entities)
	newTopic := strings.ToUpper(strings.TrimSpace(scored.PrimaryTopicKey))

	var best *model.IntelEvent
	bestScore := 0.0

	for i := range recent {
		cand := &recent[i]
		// Same source with identical raw title is always a duplicate
		if cand.SourceName == raw.SourceName && strings.EqualFold(strings.TrimSpace(cand.RawTitle), strings.TrimSpace(raw.Title)) {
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

// mergeCorroborationNote appends a newly corroborating outlet into verification_note without duplicates.
func mergeCorroborationNote(existingNote, newSource string) (string, bool) {
	src := strings.TrimSpace(newSource)
	if src == "" {
		return existingNote, false
	}
	if strings.Contains(existingNote, src) {
		return existingNote, false
	}
	if strings.TrimSpace(existingNote) == "" {
		return fmt.Sprintf("多源信息校对印证：另见 %s 同步报道（已自动合并去重）", src), true
	}
	return fmt.Sprintf("%s；另见 %s 同步报道", strings.TrimRight(strings.TrimSpace(existingNote), "；;。"), src), true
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
		norm := strings.ToUpper(strings.TrimSpace(e))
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
