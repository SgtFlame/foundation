// Package prosody is poetry without a model (forge 35f-5): syllables and
// stress from the CMU Pronouncing Dictionary (bundled; its licence is
// CMUDICT-LICENSE beside it), with rules for words it lacks, a line's
// meter, rhymes and rhyme schemes, and fixed forms checked line by line.
// English only; Language names what a caller asked for so others can be
// added.
package prosody

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// English is the only language it knows.
const English = "en"

//go:embed cmudict.dict.gz
var cmudictGz []byte

var (
	loadOnce sync.Once
	dict     map[string][][]string // word → pronunciations, each its phones
	byRhyme  map[string][]string   // rhyme part → words
)

func load() {
	loadOnce.Do(func() {
		dict = make(map[string][][]string, 130000)
		byRhyme = map[string][]string{}
		zr, err := gzip.NewReader(bytes.NewReader(cmudictGz))
		if err != nil {
			return
		}
		sc := bufio.NewScanner(zr)
		sc.Buffer(make([]byte, 1<<16), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if i := strings.Index(line, "#"); i >= 0 {
				line = line[:i]
			}
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			w := f[0]
			alt := false
			if i := strings.Index(w, "("); i > 0 {
				w, alt = w[:i], true
			}
			dict[w] = append(dict[w], f[1:])
			if !alt && !strings.ContainsAny(w, "'.-_") && wordLike(w, f[1:]) {
				p := rhymePart(f[1:])
				byRhyme[p] = append(byRhyme[p], w)
			}
		}
	})
}

// wordLike leaves acronyms and spellings out of the rhyme lists: a word
// read letter by letter has more syllables than its vowels.
func wordLike(w string, phones []string) bool {
	syl := 0
	for _, p := range phones {
		if isVowelPhone(p) {
			syl++
		}
	}
	g := guessSyllables(w)
	if len(w) < 2 || !strings.ContainsAny(w, "aeiouy") || strings.Contains(w, w[:1]+w[:1]+w[:1]) {
		return false
	}
	if len(w) <= 4 {
		return g == syl
	}
	return g-syl <= 1 && syl-g <= 1
}

// Word is a word's pronunciation as prosody reads it.
type Word struct {
	Text      string `json:"text"`
	Syllables int    `json:"syllables"`
	// Stress is one digit a syllable: 1 primary, 2 secondary, 0 none
	Stress string `json:"stress"`
	// Known is whether the dictionary has it; otherwise rules guessed
	Known  bool     `json:"known"`
	Phones []string `json:"phones,omitempty"`
}

// normal is a word as the dictionary keys it: lower case, letters and
// inner apostrophes only.
func normal(w string) string {
	w = strings.ToLower(strings.ReplaceAll(w, "’", "'"))
	w = strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return w
}

func isVowelPhone(p string) bool {
	return p != "" && p[len(p)-1] >= '0' && p[len(p)-1] <= '9'
}

// WordOf reads a word: from the dictionary (its first pronunciation), else
// by rules.
func WordOf(text string) Word {
	load()
	w := normal(text)
	if w == "" {
		return Word{Text: text}
	}
	if prons, ok := dict[w]; ok {
		phones := prons[0]
		var stress strings.Builder
		for _, p := range phones {
			if isVowelPhone(p) {
				stress.WriteByte(p[len(p)-1])
			}
		}
		return Word{Text: text, Syllables: stress.Len(), Stress: stress.String(), Known: true, Phones: phones}
	}
	n := guessSyllables(w)
	stress := strings.Repeat("0", n)
	if n > 0 {
		at := 0
		if n >= 3 {
			at = n - 3 // antepenultimate, as Latinate words mostly are
		}
		stress = stress[:at] + "1" + stress[at+1:]
	}
	return Word{Text: text, Syllables: n, Stress: stress}
}

// stressesOf are a word's stress patterns, one per pronunciation the
// dictionary has (the first first), or the rules' one.
func stressesOf(text string) []string {
	load()
	prons := dict[normal(text)]
	if len(prons) == 0 {
		return []string{WordOf(text).Stress}
	}
	var out []string
	for _, phones := range prons {
		var b strings.Builder
		for _, p := range phones {
			if isVowelPhone(p) {
				b.WriteByte(p[len(p)-1])
			}
		}
		out = append(out, b.String())
	}
	return out
}

// guessSyllables counts vowel groups, less a silent final e.
func guessSyllables(w string) int {
	w = strings.ReplaceAll(w, "'", "")
	vowel := func(r byte) bool { return strings.IndexByte("aeiouy", r) >= 0 }
	n, prev := 0, false
	for i := 0; i < len(w); i++ {
		v := vowel(w[i])
		if v && !prev {
			n++
		}
		prev = v
	}
	if n > 1 && strings.HasSuffix(w, "e") && !strings.HasSuffix(w, "le") && !strings.HasSuffix(w, "ee") {
		n--
	}
	if n == 0 && len(w) > 0 {
		n = 1
	}
	return n
}

// Words splits a line into its words (letters, digits and inner
// apostrophes and hyphens), hyphenated words apart.
func Words(line string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(line, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' || r == '’')
	}) {
		if w := normal(f); w != "" {
			out = append(out, f)
		}
	}
	return out
}

// Syllables counts a text's syllables.
func Syllables(text string) int {
	n := 0
	for _, w := range Words(text) {
		n += WordOf(w).Syllables
	}
	return n
}

// rhymePart is the phones from the last stressed vowel to the end, stress
// marks dropped: what two words share when they rhyme.
func rhymePart(phones []string) string {
	at := -1
	for i := len(phones) - 1; i >= 0; i-- {
		p := phones[i]
		if isVowelPhone(p) {
			if at < 0 {
				at = i
			}
			if p[len(p)-1] == '1' || p[len(p)-1] == '2' {
				at = i
				break
			}
		}
	}
	if at < 0 {
		return strings.Join(phones, " ")
	}
	tail := make([]string, 0, len(phones)-at)
	for _, p := range phones[at:] {
		tail = append(tail, strings.TrimRight(p, "012"))
	}
	return strings.Join(tail, " ")
}

// Rhymes are words that rhyme perfectly with word, shortest first, at most
// limit (20 when 0).
func Rhymes(word string, limit int) []string {
	load()
	if limit <= 0 {
		limit = 20
	}
	w := WordOf(word)
	if !w.Known {
		return nil
	}
	self := normal(word)
	var out []string
	for _, c := range byRhyme[rhymePart(w.Phones)] {
		if c != self && !strings.HasSuffix(c, self) && !strings.HasSuffix(self, c) {
			out = append(out, c)
		}
	}
	byLook(out, self)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// byLook sorts words spelt with the same ending as like first (bay, hay
// for day), then shortest, then alphabetically; the dictionary has no
// word frequencies.
func byLook(ws []string, like string) {
	end := like
	if len(end) > 2 {
		end = end[len(end)-2:]
	}
	sort.SliceStable(ws, func(i, j int) bool {
		ei, ej := len(ws[i]) > 2 && strings.HasSuffix(ws[i], end), len(ws[j]) > 2 && strings.HasSuffix(ws[j], end)
		if ei != ej {
			return ei
		}
		if len(ws[i]) != len(ws[j]) {
			return len(ws[i]) < len(ws[j])
		}
		return ws[i] < ws[j]
	})
}

// WithStress are words whose stress pattern is pattern (digits as Word's,
// 2 matching 1), shortest first, at most limit (20 when 0); rhyming with
// rhyme when given.
func WithStress(pattern, rhyme string, limit int) []string {
	load()
	if limit <= 0 {
		limit = 20
	}
	want := strings.ReplaceAll(pattern, "2", "1")
	var pool []string
	if rhyme != "" {
		r := WordOf(rhyme)
		if !r.Known {
			return nil
		}
		pool = byRhyme[rhymePart(r.Phones)]
	} else {
		for _, ws := range byRhyme {
			pool = append(pool, ws...)
		}
	}
	var out []string
	for _, c := range pool {
		w := WordOf(c)
		if strings.ReplaceAll(w.Stress, "2", "1") == want && normal(c) != normal(rhyme) {
			out = append(out, c)
		}
	}
	byLook(out, normal(rhyme))
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
