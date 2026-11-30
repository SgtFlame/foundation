package text

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// NamePair is two names too alike to tell apart on the page (forge
// 35f-3), with why.
type NamePair struct {
	A, B string
	Why  string
}

// foldName is a name lower-cased without accents, spaces or punctuation.
func foldName(s string) []rune {
	var out []rune
	for _, r := range norm.NFD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			out = append(out, unicode.ToLower(r))
		}
	}
	return out
}

func editDistance(a, b []rune) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// SimilarNames are the pairs of names too alike: one or two letters apart
// for their length (one under seven letters, two from seven), or one the
// other's start (Kael and Kaelen), ignoring case and accents. Each pair
// once, in the names' order; the same name twice is not a pair.
func SimilarNames(names []string) []NamePair {
	var out []NamePair
	seen := map[string]bool{}
	var kept []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		k := string(foldName(n))
		if len([]rune(k)) < 3 || seen[k] {
			continue
		}
		seen[k] = true
		kept = append(kept, n)
	}
	for i := 0; i < len(kept); i++ {
		a := foldName(kept[i])
		for j := i + 1; j < len(kept); j++ {
			b := foldName(kept[j])
			short := min(len(a), len(b))
			limit := 1
			if short >= 7 {
				limit = 2
			}
			if d := editDistance(a, b); d <= limit {
				why := "one letter apart"
				if d == 2 {
					why = "two letters apart"
				}
				out = append(out, NamePair{A: kept[i], B: kept[j], Why: why})
				continue
			}
			if short >= 4 && (strings.HasPrefix(string(a), string(b)) || strings.HasPrefix(string(b), string(a))) {
				out = append(out, NamePair{A: kept[i], B: kept[j], Why: "one begins the other"})
			}
		}
	}
	return out
}
