// Package fuzzy provides fuzzy string matching and ranking for command history search.
// It combines substring/prefix matching on individual words with Damerau-Levenshtein
// edit distance for typo tolerance. Each search token must match a word in the target.
package fuzzy

import (
	"sort"
	"strings"
)

// Scoring constants.
const (
	scoreExactWord  = 100 // token equals word exactly
	scorePrefixBase = 60  // token is a prefix of a word
	scoreContains   = 40  // token is a substring of a word
	scoreEditBase   = 20  // token is within edit distance of a word
)

// Match holds the score and original index of a matched target string.
type Match struct {
	Score int
	Index int
}

// wordReplacer replaces common shell separators with spaces for tokenization.
var wordReplacer = strings.NewReplacer(
	"/", " ",
	"=", " ",
	":", " ",
	";", " ",
	"|", " ",
	"\"", " ",
	"'", " ",
	"[", " ",
	"]", " ",
	"(", " ",
	")", " ",
	"{", " ",
	"}", " ",
)

// damerauLevenshtein computes the Optimal String Alignment distance between two strings,
// which counts insertions, deletions, substitutions, and transpositions of adjacent
// characters (runes) as single edits.
func damerauLevenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}

	d := make([][]int, la+1)
	for i := range d {
		d[i] = make([]int, lb+1)
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}

	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d[i][j] = min(
				d[i-1][j]+1,
				d[i][j-1]+1,
				d[i-1][j-1]+cost,
			)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+cost)
			}
		}
	}
	return d[la][lb]
}

// splitWords splits a command string into searchable words, splitting on common
// shell separators and stripping punctuation. For example:
//
//	`git commit -am "[OPS-2453] fix"` -> ["git", "commit", "am", "OPS-2453", "OPS", "2453", "fix"]
func splitWords(s string) []string {
	s = wordReplacer.Replace(s)

	raw := strings.Fields(s)
	words := make([]string, 0, 2*len(raw))
	for _, w := range raw {
		// Strip leading dashes (flags like -am, --force)
		clean := strings.TrimLeft(w, "-")
		if clean == "" {
			continue
		}
		// Strip trailing punctuation
		clean = strings.TrimRight(clean, ".,;:!?")
		if clean == "" {
			continue
		}
		words = append(words, clean)
		// Also split on internal hyphens (e.g. "OPS-2453" -> "OPS", "2453")
		if strings.Contains(clean, "-") {
			for p := range strings.SplitSeq(clean, "-") {
				if p != "" {
					words = append(words, p)
				}
			}
		}
		// Also split on dots (e.g. "deploy-prod.yaml" -> also "yaml")
		if strings.Contains(clean, ".") {
			for p := range strings.SplitSeq(clean, ".") {
				if p != "" {
					words = append(words, p)
				}
			}
		}
	}
	return words
}

// maxEditDistance returns the maximum allowed edit distance for a
// token of the given length. Short tokens require exact matches; longer tokens
// allow more edits.
func maxEditDistance(tokenLen int) int {
	if tokenLen <= 2 {
		return 0
	}
	if tokenLen <= 5 {
		return 1
	}
	return 2
}

// scoreTokenAgainstWord scores a single token against a single word.
// Returns (score, matched). Higher scores = better matches.
func scoreTokenAgainstWord(token, word string) (int, bool) {
	tLower := strings.ToLower(token)
	wLower := strings.ToLower(word)

	// Exact match
	if tLower == wLower {
		return scoreExactWord, true
	}

	tRunes := []rune(tLower)
	wRunes := []rune(wLower)

	// Prefix match (token is a prefix of word)
	if strings.HasPrefix(wLower, tLower) {
		// Bonus for covering more of the word
		coverage := len(tRunes) * 100 / len(wRunes)
		return scorePrefixBase + coverage/5, true
	}

	// Substring match (token appears inside word)
	if len(tRunes) >= 2 && strings.Contains(wLower, tLower) {
		return scoreContains, true
	}

	// Edit distance match (typo tolerance)
	maxDist := maxEditDistance(len(tRunes))
	if maxDist > 0 {
		// Each character of difference in length takes an edit, so most words
		// are out without a closer look.
		if diff := len(tRunes) - len(wRunes); -maxDist <= diff && diff <= maxDist {
			if dist := damerauLevenshtein(tLower, wLower); dist <= maxDist {
				return scoreEditBase + (maxDist-dist)*10, true
			}
		}
		// Also try prefix edit distance for longer words.
		// This handles truncated+typo input like "srti" matching "strip":
		// try word prefixes from len(token) to len(token)+maxDist chars.
		if len(wRunes) > len(tRunes) {
			end := min(len(tRunes)+maxDist, len(wRunes))
			for pl := len(tRunes); pl <= end; pl++ {
				if dist := damerauLevenshtein(tLower, string(wRunes[:pl])); dist <= maxDist {
					return scoreEditBase + (maxDist-dist)*5, true
				}
			}
		}
	}

	return 0, false
}

// A scorer matches targets against a search pattern. It remembers the scores of
// the words it has seen, since most commands consist of the same few words.
type scorer struct {
	tokens []string
	known  []map[string]int // For each token, the score of words; 0 if they do not match
}

func newScorer(pattern string) scorer {
	s := scorer{tokens: strings.Fields(pattern)}
	s.known = make([]map[string]int, len(s.tokens))
	for i := range s.known {
		s.known[i] = make(map[string]int)
	}
	return s
}

// score returns the total score of a target and whether all tokens matched.
func (s scorer) score(target string) (int, bool) {
	if len(s.tokens) == 0 {
		return 0, true
	}
	words := splitWords(target)
	total := 0
	for i := range s.tokens {
		best := 0
		for _, word := range words {
			best = max(best, s.scoreWord(i, word))
		}
		if best == 0 {
			return 0, false
		}
		total += best
	}
	return total, true
}

// scoreWord returns the score of a word for the i-th token.
func (s scorer) scoreWord(i int, word string) int {
	score, ok := s.known[i][word]
	if !ok {
		score, _ = scoreTokenAgainstWord(s.tokens[i], word)
		s.known[i][word] = score
	}
	return score
}

// Score evaluates how well a multi-word search pattern matches a target string.
// Every whitespace-separated token in the pattern must match a word in the target
// for the overall match to succeed. Returns the total score and whether all tokens matched.
func Score(pattern, target string) (int, bool) {
	return newScorer(pattern).score(target)
}

// Rank scores every target string against the pattern and returns matches sorted
// by score in descending order. Non-matching targets are excluded from results.
// Targets with equal scores keep their order.
func Rank(pattern string, targets []string) []Match {
	var matches []Match
	s := newScorer(pattern)
	for i, t := range targets {
		if score, ok := s.score(t); ok {
			matches = append(matches, Match{Score: score, Index: i})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].Score > matches[j].Score
	})
	return matches
}
