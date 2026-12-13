package store

import (
	"strings"
	"unicode"
)

// BuildCJKSearchTokens generates space-separated CJK unigrams + bigrams alongside normalized
// ASCII/alphanumeric words so SQLite FTS5 unicode61 matches Chinese substrings and tickers cleanly.
func BuildCJKSearchTokens(parts ...string) string {
	seen := make(map[string]struct{}, 64)
	var tokens []string
	add := func(tok string) {
		if tok == "" {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}

	for _, part := range parts {
		runes := []rune(strings.ToLower(part))
		var asciiBuf strings.Builder
		var cjkRun []rune

		flushASCII := func() {
			if asciiBuf.Len() > 0 {
				add(asciiBuf.String())
				asciiBuf.Reset()
			}
		}
		flushCJK := func() {
			if len(cjkRun) == 0 {
				return
			}
			for i, r := range cjkRun {
				add(string(r))
				if i+1 < len(cjkRun) {
					add(string(cjkRun[i : i+2]))
				}
			}
			cjkRun = cjkRun[:0]
		}

		for _, r := range runes {
			switch {
			case isCJK(r):
				flushASCII()
				cjkRun = append(cjkRun, r)
			case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.':
				flushCJK()
				asciiBuf.WriteRune(r)
			default:
				flushASCII()
				flushCJK()
			}
		}
		flushASCII()
		flushCJK()
	}

	return strings.Join(tokens, " ")
}

const (
	maxFTSQueryRunes = 256
	maxFTSClauses    = 32
)

// BuildFTSQuery converts a user query string (mixed Chinese/English/tickers) into a safe FTS5 MATCH query.
func BuildFTSQuery(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if r := []rune(raw); len(r) > maxFTSQueryRunes {
		raw = string(r[:maxFTSQueryRunes])
	}
	fields := strings.Fields(raw)
	var clauses []string
	for _, field := range fields {
		if len(clauses) >= maxFTSClauses {
			break
		}
		upper := strings.ToUpper(field)
		if upper == "OR" || upper == "AND" || upper == "NOT" {
			clauses = append(clauses, upper)
			continue
		}
		runes := []rune(strings.ToLower(field))
		hasCJK := false
		for _, r := range runes {
			if isCJK(r) {
				hasCJK = true
				break
			}
		}
		if !hasCJK {
			clean := sanitizeFTSTerm(field)
			if clean != "" {
				clauses = append(clauses, `"`+clean+`"*`)
			}
			continue
		}

		// For CJK phrases, require all bigrams (or unigram if length 1) to match search_tokens.
		var sub []string
		var cjkRun []rune
		var asciiBuf strings.Builder
		flushASCII := func() {
			if asciiBuf.Len() > 0 {
				clean := sanitizeFTSTerm(asciiBuf.String())
				if clean != "" {
					sub = append(sub, `"`+clean+`"*`)
				}
				asciiBuf.Reset()
			}
		}
		flushCJK := func() {
			if len(cjkRun) == 0 {
				return
			}
			if len(cjkRun) == 1 {
				sub = append(sub, `"`+string(cjkRun[0])+`"`)
			} else {
				for i := 0; i < len(cjkRun)-1; i++ {
					sub = append(sub, `"`+string(cjkRun[i:i+2])+`"`)
				}
			}
			cjkRun = cjkRun[:0]
		}
		for _, r := range runes {
			if isCJK(r) {
				flushASCII()
				cjkRun = append(cjkRun, r)
			} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
				flushCJK()
				asciiBuf.WriteRune(r)
			} else {
				flushASCII()
				flushCJK()
			}
		}
		flushASCII()
		flushCJK()
		if len(sub) > 0 {
			clauses = append(clauses, "("+strings.Join(sub, " AND ")+")")
		}
	}
	if len(clauses) == 0 {
		return ""
	}
	var out []string
	for _, c := range clauses {
		isOp := isFTSOperator(c)
		if len(out) == 0 {
			if !isOp {
				out = append(out, c)
			}
			continue
		}
		prevIsOp := isFTSOperator(out[len(out)-1])
		if isOp {
			if prevIsOp {
				out[len(out)-1] = c
			} else {
				out = append(out, c)
			}
			continue
		}
		if !prevIsOp {
			out = append(out, "AND")
		}
		out = append(out, c)
	}
	for len(out) > 0 && isFTSOperator(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, " ")
}

func isFTSOperator(s string) bool {
	return s == "OR" || s == "AND" || s == "NOT"
}

func sanitizeFTSTerm(s string) string {
	var b strings.Builder
	hasAlnum := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasAlnum = true
			b.WriteRune(r)
		} else if r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	if !hasAlnum {
		return ""
	}
	return b.String()
}

func isCJK(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0xF900 && r <= 0xFAFF)
}

// BuildFTSRecallQuery converts a title/summary into a relaxed OR-based FTS5 query
// (salient ASCII words + CJK bigrams) suitable for BM25 top-K candidate recall.
func BuildFTSRecallQuery(text string, maxTerms int) string {
	if maxTerms <= 0 {
		maxTerms = 24
	}
	seen := make(map[string]struct{}, maxTerms)
	terms := make([]string, 0, maxTerms)
	add := func(tok string) {
		if len(terms) >= maxTerms || tok == "" {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		terms = append(terms, `"`+tok+`"`)
	}

	var asciiBuf strings.Builder
	var cjkRun []rune
	flushASCII := func() {
		if asciiBuf.Len() >= 2 {
			clean := sanitizeFTSTerm(asciiBuf.String())
			if len(clean) >= 2 && !isFTSOperator(strings.ToUpper(clean)) {
				add(clean)
			}
		}
		asciiBuf.Reset()
	}
	flushCJK := func() {
		if len(cjkRun) >= 2 {
			for i := 0; i+1 < len(cjkRun) && len(terms) < maxTerms; i++ {
				add(string(cjkRun[i : i+2]))
			}
		}
		cjkRun = cjkRun[:0]
	}

	for _, r := range strings.ToLower(text) {
		switch {
		case isCJK(r):
			flushASCII()
			cjkRun = append(cjkRun, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			asciiBuf.WriteRune(r)
		default:
			flushASCII()
			flushCJK()
		}
		if len(terms) >= maxTerms {
			break
		}
	}
	flushASCII()
	flushCJK()
	if len(terms) == 0 {
		return ""
	}
	return strings.Join(terms, " OR ")
}
