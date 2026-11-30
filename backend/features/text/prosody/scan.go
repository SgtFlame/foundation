package prosody

import (
	"strings"
)

// Feet are the meters a line is scanned against.
var Feet = []struct {
	Name    string
	Pattern string // 0 unstressed, 1 stressed
}{
	{"iambic", "01"},
	{"trochaic", "10"},
	{"anapestic", "001"},
	{"dactylic", "100"},
}

var lengthNames = []string{"", "monometer", "dimeter", "trimeter", "tetrameter", "pentameter", "hexameter", "heptameter", "octameter"}

// Line is a line scanned.
type Line struct {
	Text      string `json:"text"`
	Words     []Word `json:"words"`
	Syllables int    `json:"syllables"`
	// Stress is one digit a syllable, as Word's
	Stress string `json:"stress"`
	// Foot, Feet and Meter are the best fitting meter, e.g. iambic, 5,
	// iambic pentameter; Confidence how well it fits, 0 to 1
	Foot       string  `json:"foot"`
	Feet       int     `json:"feet"`
	Meter      string  `json:"meter"`
	Confidence float64 `json:"confidence"`
	// Rhyme is its letter in its stanza's scheme; empty for a blank line
	Rhyme string `json:"rhyme,omitempty"`
	// End is its last word
	End string `json:"end,omitempty"`
}

// ScanLine scans one line, choosing among a word's pronunciations
// (temperate in three syllables or two) the ones that fit a meter best.
func ScanLine(text string) Line { return scanLine(text, 0) }

// scanLine scans a line, preferring pronunciations that give it target
// syllables when target is more than 0 (a form's line).
func scanLine(text string, target int) Line {
	l := Line{Text: text}
	words := Words(text)
	choice := make([][]string, len(words))
	pick := make([]int, len(words))
	for i, w := range words {
		l.Words = append(l.Words, WordOf(w))
		choice[i] = stressesOf(w)
		l.End = w
	}
	score := func() (float64, string, int, string, []bool) {
		var stress strings.Builder
		var mono []bool
		for i := range words {
			st := choice[i][pick[i]]
			stress.WriteString(st)
			for range st {
				mono = append(mono, len(st) == 1)
			}
		}
		best, foot, feet := -1.0, "", 0
		if stress.Len() == 0 {
			return 0, "", 0, "", nil
		}
		for _, f := range Feet {
			if conf, n := fit(stress.String(), mono, f.Pattern); conf > best {
				best, foot, feet = conf, f.Name, n
			}
		}
		return best, foot, feet, stress.String(), mono
	}
	objective := func() float64 {
		c, _, _, st, _ := score()
		if target > 0 {
			d := len(st) - target
			if d < 0 {
				d = -d
			}
			c -= 0.5 * float64(d)
		}
		return c
	}
	best := objective()
	for i := range words {
		for k := 1; k < len(choice[i]); k++ {
			was := pick[i]
			pick[i] = k
			if c := objective(); c > best+1e-9 {
				best = c
			} else {
				pick[i] = was
			}
		}
	}
	conf, foot, feet, stress, _ := score()
	for i := range words {
		l.Words[i].Stress, l.Words[i].Syllables = choice[i][pick[i]], len(choice[i][pick[i]])
	}
	l.Stress, l.Syllables = stress, len(stress)
	if l.Syllables == 0 {
		return l
	}
	l.Foot, l.Feet, l.Confidence = foot, feet, conf
	l.Meter = MeterName(l.Foot, l.Feet)
	return l
}

// MeterName names a meter: iambic pentameter.
func MeterName(foot string, feet int) string {
	if feet > 0 && feet < len(lengthNames) {
		return foot + " " + lengthNames[feet]
	}
	return foot
}

// fit says how well a stress pattern fits a foot, allowing a rising
// line to lose its first unstressed syllables (a headless line) or gain
// one at the end (a feminine ending), and a falling line to lose its last
// unstressed syllables (catalexis) or gain one at the start (anacrusis).
func fit(stress string, mono []bool, foot string) (float64, int) {
	n, k := len(stress), len(foot)
	rising := foot[k-1] == '1'
	best, bestFeet := -100.0, 1
	for feet := max(1, n/k-1); feet <= n/k+1; feet++ {
		t := strings.Repeat(foot, feet)
		adjust := 0
		switch {
		case len(t) > n:
			drop := len(t) - n
			if drop >= k {
				continue
			}
			if rising {
				t = t[drop:]
			} else {
				t = t[:n]
			}
			adjust = drop
		case len(t) < n:
			if n-len(t) > 1 {
				continue
			}
			if rising {
				t += "0"
			} else {
				t = "0" + t
			}
			adjust = 1
		}
		cost := 0.05 * float64(adjust)
		for i := 0; i < n; i++ {
			got, stressed, want := stress[i], stress[i] == '1', t[i] == '1'
			switch {
			case got == '2' || mono[i]:
				if stressed != want && got != '2' {
					cost += 0.3
				}
			case stressed != want:
				cost++
			}
		}
		if c := 1 - cost/float64(n); c > best {
			best, bestFeet = c, feet
		}
	}
	return best, bestFeet
}

// Stanzas splits a poem into stanzas of lines at blank lines.
func Stanzas(poem string) [][]string {
	var out [][]string
	var cur []string
	for _, raw := range strings.Split(strings.ReplaceAll(poem, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, " \t\\")
		if strings.TrimSpace(line) == "" {
			if len(cur) > 0 {
				out = append(out, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// Scansion is a poem scanned: its stanzas' lines with their meters and
// rhyme letters (a scheme running across the poem, so a refrain keeps its
// letter), and each stanza's scheme.
type Scansion struct {
	Stanzas [][]Line `json:"stanzas"`
	Schemes []string `json:"schemes"`
	// Scheme is every stanza's scheme, spaced
	Scheme string `json:"scheme"`
	Lines  int    `json:"lines"`
	// Meter is the meter most lines have
	Meter string `json:"meter"`
}

// Scan scans a poem.
func Scan(poem string) Scansion {
	var s Scansion
	var ends []string
	var letters []string
	meters := map[string]int{}
	for _, stanza := range Stanzas(poem) {
		var lines []Line
		var scheme strings.Builder
		for _, text := range stanza {
			l := ScanLine(text)
			letter := ""
			for i, e := range ends {
				if k := RhymeKind(e, l.End); k == "perfect" || k == "identical" || k == "eye" {
					letter = letters[i]
					break
				}
			}
			if letter == "" {
				letter = nextLetter(len(uniq(letters)))
			}
			ends, letters = append(ends, l.End), append(letters, letter)
			l.Rhyme = letter
			scheme.WriteString(letter)
			if l.Meter != "" {
				meters[l.Meter]++
			}
			lines = append(lines, l)
			s.Lines++
		}
		s.Stanzas = append(s.Stanzas, lines)
		s.Schemes = append(s.Schemes, scheme.String())
	}
	s.Scheme = strings.Join(s.Schemes, " ")
	most := 0
	for m, n := range meters {
		if n > most || n == most && m < s.Meter {
			s.Meter, most = m, n
		}
	}
	return s
}

func uniq(xs []string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func nextLetter(i int) string {
	if i < 26 {
		return string(rune('a' + i))
	}
	return string(rune('a'+i%26)) + string(rune('0'+i/26))
}

// RhymeKind says how two words rhyme: identical (the same word), perfect
// (the same sounds from the last stressed vowel), eye (spelt alike at the
// end but sounding unlike, as older verse rhymes), slant (the same final
// consonants after another vowel), or empty. A scheme counts identical,
// perfect and eye rhymes.
func RhymeKind(a, b string) string {
	na, nb := normal(a), normal(b)
	if na == "" || nb == "" {
		return ""
	}
	if na == nb {
		return "identical"
	}
	wa, wb := WordOf(a), WordOf(b)
	if wa.Known && wb.Known {
		pa, pb := strings.Fields(rhymePart(wa.Phones)), strings.Fields(rhymePart(wb.Phones))
		if strings.Join(pa, " ") == strings.Join(pb, " ") {
			return "perfect"
		}
		if len(na) >= 3 && len(nb) >= 3 && na[len(na)-3:] == nb[len(nb)-3:] {
			return "eye"
		}
		// slant: the same final consonants after a different vowel
		// (consonance), or the same vowel with no consonants after it
		if len(pa) > 1 && len(pb) > 1 && strings.Join(pa[1:], " ") == strings.Join(pb[1:], " ") ||
			len(pa) == 1 && len(pb) == 1 && pa[0] == pb[0] {
			return "slant"
		}
		return ""
	}
	// Unknown words: by spelling from the last vowel group
	if tail(na) == tail(nb) {
		return "perfect"
	}
	return ""
}

func tail(w string) string {
	i := len(w) - 1
	for i >= 0 && strings.IndexByte("aeiouy", w[i]) < 0 {
		i--
	}
	for i > 0 && strings.IndexByte("aeiouy", w[i-1]) >= 0 {
		i--
	}
	if i < 0 {
		return w
	}
	return w[i:]
}
