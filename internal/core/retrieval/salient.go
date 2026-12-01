package retrieval

import (
	"sort"
	"strings"
	"unicode/utf8"

	"gp/internal/core/compaction"
)

const (
	// DefaultHeavyDigestTokens is the default token cap for condensed heavy-hitter digests and salient passages.
	DefaultHeavyDigestTokens = 420
)

// TruncateUTF8Bytes truncates s to at most maxBytes without splitting multi-byte UTF-8 runes.
func TruncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// IsStructuralAnchorLine reports whether a trimmed line carries structural code/schema/diagnostic signal
// worth preserving in condensed digests and salient passages.
func IsStructuralAnchorLine(tr string) bool {
	if tr == "" {
		return false
	}
	prefixes := []string{"#", "##", "###", "func ", "type ", "class ", "def ", "diff --git", "SELECT ", "FROM ", "title:", "> [!", "ERROR", "FAIL", "panic:"}
	for _, p := range prefixes {
		if strings.HasPrefix(tr, p) {
			return true
		}
	}
	return strings.Contains(tr, ".go:") || strings.Contains(tr, ".proto") || strings.Contains(tr, "TODO")
}

// ExtractQuerySalientPassage extracts high-signal lines (header provenance + query term/entity hits
// with +/-1 surrounding context) from an oversized historical entry within maxTokens.
func ExtractQuerySalientPassage(raw, query string, qEnts []string, maxTokens int) (string, int) {
	if maxTokens <= 0 {
		maxTokens = DefaultHeavyDigestTokens
	}
	lines := strings.Split(raw, "\n")
	if len(lines) <= 8 {
		return raw, int(compaction.EstimateTextTokens(raw))
	}

	qToks := CodeTokenize(query)
	qTermSet := make(map[string]struct{}, len(qToks)+len(qEnts))
	for _, qt := range qToks {
		if len(qt) >= 2 {
			qTermSet[qt] = struct{}{}
		}
	}
	for _, qe := range qEnts {
		if low := strings.ToLower(strings.TrimSpace(qe)); low != "" {
			qTermSet[low] = struct{}{}
		}
	}

	type lineScore struct {
		idx   int
		score float64
	}
	scores := make([]lineScore, len(lines))
	for i, ln := range lines {
		s := 0.0
		tr := strings.TrimSpace(ln)
		if tr == "" {
			scores[i] = lineScore{idx: i, score: 0}
			continue
		}
		if i < 4 {
			s += 1.5
		}
		if IsStructuralAnchorLine(tr) {
			s += 1.2
		}
		low := strings.ToLower(tr)
		for qt := range qTermSet {
			if strings.Contains(low, qt) {
				if len(qt) >= 6 {
					s += 3.0
				} else {
					s += 1.5
				}
			}
		}
		for _, tok := range CodeTokenize(tr) {
			if _, ok := qTermSet[tok]; ok {
				s += 2.0
			}
		}
		scores[i] = lineScore{idx: i, score: s}
	}

	sort.Slice(scores, func(i, j int) bool {
		if scores[i].score == scores[j].score {
			return scores[i].idx < scores[j].idx
		}
		return scores[i].score > scores[j].score
	})

	picked := make([]bool, len(lines))
	budget := maxTokens - 24
	if budget < 120 {
		budget = maxTokens
	}
	used := 0

	tryPick := func(idx int) bool {
		if idx < 0 || idx >= len(lines) || picked[idx] {
			return true
		}
		ln := lines[idx]
		if len(ln) > 400 {
			ln = TruncateUTF8Bytes(ln, 400) + "..."
		}
		tk := int(compaction.EstimateTextTokens(ln)) + 1
		if used+tk > budget && used > 0 {
			return false
		}
		picked[idx] = true
		used += tk
		return true
	}

	// Preserve leading 2 lines for provenance context.
	_ = tryPick(0)
	_ = tryPick(1)

	for _, ls := range scores {
		if ls.score <= 0 && used >= budget/2 {
			break
		}
		if !tryPick(ls.idx) {
			break
		}
		if ls.score > 1.0 {
			_ = tryPick(ls.idx - 1)
			_ = tryPick(ls.idx + 1)
		}
	}

	var body strings.Builder
	prev := -1
	for i, ln := range lines {
		if !picked[i] {
			continue
		}
		if prev >= 0 && i > prev+1 {
			body.WriteString("...\n")
		}
		if len(ln) > 400 {
			ln = TruncateUTF8Bytes(ln, 400) + "..."
		}
		body.WriteString(ln)
		body.WriteByte('\n')
		prev = i
	}
	trimmed := strings.TrimSpace(body.String())
	if trimmed == "" {
		return raw, int(compaction.EstimateTextTokens(raw))
	}
	return trimmed, int(compaction.EstimateTextTokens(trimmed))
}
