package text

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Finding is one thing a style check found (forge 35f-1): what kind, the
// quote it is about (exactly as the text has it, for a comment anchored to
// it), where (character offsets, end exclusive) and what to do about it.
type Finding struct {
	Kind    string `json:"kind"`
	Quote   string `json:"quote"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Message string `json:"message"`
}

// Readability is a text's readability (forge 35f-1): its sentences and
// words, words per sentence, the Flesch reading ease (higher is easier:
// 60 to 70 is plain English), the share of sentences that look passive,
// and findings for sentences longer than the limit and passive ones.
type Readability struct {
	Sentences        int       `json:"sentences"`
	Words            int       `json:"words"`
	WordsPerSentence float64   `json:"wordsPerSentence"`
	ReadingEase      float64   `json:"readingEase"`
	PassiveShare     float64   `json:"passiveShare"`
	Findings         []Finding `json:"findings"`
}

type span struct{ start, end int }

var (
	wordRe     = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}'’-]*`)
	sentenceRe = regexp.MustCompile(`[^.!?\n]+(?:[.!?]+["'”’)]*|\n|$)`)
	beRe       = regexp.MustCompile(`(?i)\b(am|is|are|was|were|be|been|being)\s+(?:\w+ly\s+)?(\w+)\b`)
)

// irregular past participles the passive estimate knows besides -ed.
var participles = map[string]bool{"done": true, "made": true, "given": true, "taken": true, "seen": true, "written": true, "known": true, "shown": true,
	"found": true, "built": true, "sent": true, "kept": true, "held": true, "told": true, "said": true, "put": true, "set": true, "read": true, "run": true,
	"chosen": true, "broken": true, "driven": true, "forgotten": true, "hidden": true, "spoken": true, "stolen": true, "thrown": true, "worn": true, "born": true,
	"brought": true, "bought": true, "caught": true, "taught": true, "thought": true, "left": true, "lost": true, "meant": true, "paid": true, "sold": true}

func sentences(s string) []span {
	var out []span
	for _, m := range sentenceRe.FindAllStringIndex(s, -1) {
		a, b := m[0], m[1]
		for a < b && unicode.IsSpace(rune(s[a])) {
			a++
		}
		for b > a && unicode.IsSpace(rune(s[b-1])) {
			b--
		}
		if a < b && wordRe.MatchString(s[a:b]) {
			out = append(out, span{a, b})
		}
	}
	return out
}

// syllables estimates a word's syllables: groups of vowels, less a silent
// final e, at least one.
func syllables(w string) int {
	w = strings.ToLower(w)
	n, prev := 0, false
	for _, r := range w {
		v := strings.ContainsRune("aeiouy", r)
		if v && !prev {
			n++
		}
		prev = v
	}
	if strings.HasSuffix(w, "e") && !strings.HasSuffix(w, "le") && n > 1 {
		n--
	}
	return max(n, 1)
}

// ReadabilityOf measures s; maxWords is the longest sentence it lets pass
// (25 when 0 or less).
func ReadabilityOf(s string, maxWords int) Readability {
	if maxWords <= 0 {
		maxWords = 25
	}
	r := Readability{Findings: []Finding{}}
	syl, passive := 0, 0
	for _, sp := range sentences(s) {
		text := s[sp.start:sp.end]
		words := wordRe.FindAllString(text, -1)
		r.Sentences++
		r.Words += len(words)
		for _, w := range words {
			syl += syllables(w)
		}
		if len(words) > maxWords {
			r.Findings = append(r.Findings, Finding{Kind: "long", Quote: text, Start: sp.start, End: sp.end,
				Message: fmt.Sprintf("This sentence has %d words; consider splitting it (at most %d).", len(words), maxWords)})
		}
		for _, m := range beRe.FindAllStringSubmatchIndex(text, -1) {
			p := strings.ToLower(text[m[4]:m[5]])
			if (strings.HasSuffix(p, "ed") && len(p) > 3) || participles[p] {
				passive++
				r.Findings = append(r.Findings, Finding{Kind: "passive", Quote: text[m[0]:m[1]], Start: sp.start + m[0], End: sp.start + m[1],
					Message: "This looks passive; say who does it, if it helps."})
				break
			}
		}
	}
	if r.Sentences > 0 && r.Words > 0 {
		r.WordsPerSentence = round1(float64(r.Words) / float64(r.Sentences))
		r.ReadingEase = round1(206.835 - 1.015*float64(r.Words)/float64(r.Sentences) - 84.6*float64(syl)/float64(r.Words))
		r.PassiveShare = round1(float64(passive) / float64(r.Sentences))
	}
	return r
}

func round1(f float64) float64 { return math.Round(f*100) / 100 }

// stopwords are left out of the repetition check.
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an the and or but nor so yet for of to in on at by with from as into onto upon about over under than then that this these those
		it its it's is are was were be been being am do does did done have has had i me my mine we us our you your he him his she her they them their
		not no yes if when while where which who whom whose what why how all any each every some such one two very just also only more most less
		can could will would shall should may might must there here up down out off again once said says say`) {
		stopwords[w] = true
	}
}

// Repetitions finds words used again within window words of each other
// (stop words and words under four letters left out; 30 when 0 or less),
// each repeat once per window, and sentences that open with the same word
// as the one before.
func Repetitions(s string, window int) []Finding {
	if window <= 0 {
		window = 30
	}
	out := []Finding{}
	type seen struct{ at, start int }
	last := map[string]seen{}
	reported := map[string]int{}
	for i, m := range wordRe.FindAllStringIndex(s, -1) {
		w := strings.ToLower(strings.Trim(s[m[0]:m[1]], "'’-"))
		if len([]rune(w)) < 4 || stopwords[w] {
			continue
		}
		if p, ok := last[w]; ok && i-p.at <= window {
			if r, ok := reported[w]; !ok || i-r > window {
				out = append(out, Finding{Kind: "repetition", Quote: s[m[0]:m[1]], Start: m[0], End: m[1],
					Message: fmt.Sprintf("%q again, %d words after the last; another word may read better.", s[m[0]:m[1]], i-p.at)})
				reported[w] = i
			}
		}
		last[w] = seen{i, m[0]}
	}
	prev := ""
	for _, sp := range sentences(s) {
		m := wordRe.FindStringIndex(s[sp.start:sp.end])
		first := strings.ToLower(s[sp.start+m[0] : sp.start+m[1]])
		if first == prev && (!stopwords[first] || first == "i") {
			out = append(out, Finding{Kind: "opening", Quote: s[sp.start+m[0] : sp.start+m[1]], Start: sp.start + m[0], End: sp.start + m[1],
				Message: fmt.Sprintf("Two sentences in a row open with %q.", s[sp.start+m[0]:sp.start+m[1]])})
		}
		prev = first
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// Term is a glossary entry (forge 35f-1): the term as it must be written,
// and forms to avoid in its place.
type Term struct {
	Term  string   `json:"term"`
	Avoid []string `json:"avoid,omitempty"`
}

// GlossaryCheck finds a glossary's terms written in another case
// ("Javascript" for "JavaScript") and the forms each term's entry says to
// avoid, as whole words ignoring case.
func GlossaryCheck(s string, terms []Term) []Finding {
	out := []Finding{}
	find := func(form string, fn func(m []int)) {
		form = strings.TrimSpace(form)
		if form == "" {
			return
		}
		re, err := regexp.Compile(`(?i)(^|[^\p{L}\p{N}])(` + regexp.QuoteMeta(form) + `)($|[^\p{L}\p{N}])`)
		if err != nil {
			return
		}
		for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
			fn([]int{m[4], m[5]})
		}
	}
	for _, t := range terms {
		term := strings.TrimSpace(t.Term)
		find(term, func(m []int) {
			if got := s[m[0]:m[1]]; got != term && !(m[0] == sentenceStart(s, m[0]) && strings.EqualFold(got, term) && upperFirst(term) == got) {
				out = append(out, Finding{Kind: "glossary", Quote: got, Start: m[0], End: m[1], Message: fmt.Sprintf("The glossary writes %q.", term)})
			}
		})
		for _, a := range t.Avoid {
			if strings.EqualFold(strings.TrimSpace(a), term) {
				continue
			}
			find(a, func(m []int) {
				out = append(out, Finding{Kind: "glossary", Quote: s[m[0]:m[1]], Start: m[0], End: m[1], Message: fmt.Sprintf("The glossary says %q, not %q.", term, s[m[0]:m[1]])})
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// sentenceStart is where the sentence holding offset i starts.
func sentenceStart(s string, i int) int {
	j := i
	for j > 0 {
		c := s[j-1]
		if c == '.' || c == '!' || c == '?' || c == '\n' {
			break
		}
		j--
	}
	for j < i && unicode.IsSpace(rune(s[j])) {
		j++
	}
	return j
}

func upperFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
