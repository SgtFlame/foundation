package prosody

import (
	"fmt"
	"strings"
)

// Form is a fixed form a poem may follow: its lines, stanzas, meter,
// syllables, rhyme scheme and refrains. Zero values leave a rule out.
type Form struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Lines       int    `json:"lines,omitempty"`
	// Stanzas are the lines of each stanza, in order
	Stanzas []int `json:"stanzas,omitempty"`
	// StanzaLines is every stanza's length when Stanzas is not fixed
	StanzaLines int `json:"stanzaLines,omitempty"`
	// Foot and Feet are each line's meter; FeetByLine, when set, gives
	// each line's feet in turn (repeating)
	Foot       string `json:"foot,omitempty"`
	Feet       int    `json:"feet,omitempty"`
	FeetByLine []int  `json:"feetByLine,omitempty"`
	// Syllables are each line's syllables in turn (repeating), for
	// syllabic forms
	Syllables []int `json:"syllables,omitempty"`
	// Schemes are the rhyme schemes it allows (letters a line, spaces
	// ignored; x for a line that need not rhyme); any when empty
	Schemes []string `json:"schemes,omitempty"`
	// ChainRhyme is terza rima's aba bcb cdc…
	ChainRhyme bool `json:"chainRhyme,omitempty"`
	// Unrhymed is blank verse's: no end rhymes wanted
	Unrhymed bool `json:"unrhymed,omitempty"`
	// Refrains are lines (1-based) that repeat an earlier line
	Refrains map[int]int `json:"refrains,omitempty"`
	// Sestina's end words, and a ghazal's radif (each couplet's second
	// line ends on the first couplet's last word)
	Sestina bool `json:"sestina,omitempty"`
	Ghazal  bool `json:"ghazal,omitempty"`
}

// Forms are the forms it knows.
var Forms = []Form{
	{ID: "shakespeareanSonnet", Name: "Shakespearean sonnet", Description: "Fourteen lines of iambic pentameter rhyming abab cdcd efef gg", Lines: 14, Foot: "iambic", Feet: 5, Schemes: []string{"ababcdcdefefgg"}},
	{ID: "petrarchanSonnet", Name: "Petrarchan sonnet", Description: "Fourteen lines of iambic pentameter: an octave abbaabba and a sestet cdecde or cdcdcd", Lines: 14, Foot: "iambic", Feet: 5, Schemes: []string{"abbaabbacdecde", "abbaabbacdcdcd", "abbaabbacddcee", "abbaabbacdeced"}},
	{ID: "villanelle", Name: "Villanelle", Description: "Nineteen lines, five tercets and a quatrain on two rhymes (aba … abaa), the first line repeated as lines 6, 12 and 18, the third as lines 9, 15 and 19", Lines: 19, Stanzas: []int{3, 3, 3, 3, 3, 4}, Schemes: []string{"abaabaabaabaabaabaa"}, Refrains: map[int]int{6: 1, 12: 1, 18: 1, 9: 3, 15: 3, 19: 3}},
	{ID: "sestina", Name: "Sestina", Description: "Six sestets and a three-line envoi, the first stanza's six end words returning in each stanza in the order 615243", Lines: 39, Stanzas: []int{6, 6, 6, 6, 6, 6, 3}, Sestina: true},
	{ID: "ghazal", Name: "Ghazal", Description: "Couplets, each closing on the same word or phrase (the radif) as the first couplet's two lines", StanzaLines: 2, Ghazal: true},
	{ID: "haiku", Name: "Haiku", Description: "Three lines of five, seven and five syllables", Lines: 3, Syllables: []int{5, 7, 5}},
	{ID: "tanka", Name: "Tanka", Description: "Five lines of five, seven, five, seven and seven syllables", Lines: 5, Syllables: []int{5, 7, 5, 7, 7}},
	{ID: "limerick", Name: "Limerick", Description: "Five anapestic lines rhyming aabba, lines 1, 2 and 5 of three feet and lines 3 and 4 of two", Lines: 5, Foot: "anapestic", FeetByLine: []int{3, 3, 2, 2, 3}, Schemes: []string{"aabba"}},
	{ID: "balladStanza", Name: "Ballad stanza", Description: "Quatrains of iambic tetrameter and trimeter in turn, rhyming abcb (or abab)", StanzaLines: 4, Foot: "iambic", FeetByLine: []int{4, 3, 4, 3}, Schemes: []string{"xaxa", "abab"}},
	{ID: "terzaRima", Name: "Terza rima", Description: "Tercets of iambic pentameter linked aba bcb cdc …, often closing on a couplet or a single line", Foot: "iambic", Feet: 5, ChainRhyme: true},
	{ID: "blankVerse", Name: "Blank verse", Description: "Unrhymed iambic pentameter, any number of lines", Foot: "iambic", Feet: 5, Unrhymed: true},
	{ID: "freeVerse", Name: "Free verse", Description: "No fixed meter, rhyme or length: nothing to check"},
}

// FormOf finds a form by id or name, ignoring case and spaces.
func FormOf(id string) (Form, bool) {
	k := strings.ToLower(strings.ReplaceAll(id, " ", ""))
	for _, f := range Forms {
		if strings.ToLower(f.ID) == k || strings.ToLower(strings.ReplaceAll(f.Name, " ", "")) == k {
			return f, true
		}
	}
	return Form{}, false
}

// Departure is where a poem departs from its form: a line (1-based; 0 for
// the poem), its text to anchor a comment, and what departs. A departure
// may be deliberate, so it is never fixed unasked.
type Departure struct {
	Line     int    `json:"line"`
	Quote    string `json:"quote"`
	Message  string `json:"message"`
	Severity string `json:"severity"`
}

// MinConfidence is how well a line must fit its meter.
const MinConfidence = 0.75

// Check checks a poem against a form.
func Check(poem string, f Form) []Departure {
	sc := Scan(poem)
	var lines []Line
	var stanzaOf []int
	for i, st := range sc.Stanzas {
		for _, l := range st {
			lines = append(lines, l)
			stanzaOf = append(stanzaOf, i)
		}
	}
	var out []Departure
	add := func(i int, msg, sev string) {
		d := Departure{Message: msg, Severity: sev}
		if i >= 0 && i < len(lines) {
			d.Line, d.Quote = i+1, lines[i].Text
		}
		out = append(out, d)
	}
	if len(lines) == 0 {
		return out
	}
	if f.Lines > 0 && len(lines) != f.Lines {
		add(-1, fmt.Sprintf("A %s has %d lines; this has %d.", f.Name, f.Lines, len(lines)), "warning")
	}
	if len(f.Stanzas) > 0 {
		got := make([]int, len(sc.Stanzas))
		for i, st := range sc.Stanzas {
			got[i] = len(st)
		}
		if fmt.Sprint(got) != fmt.Sprint(f.Stanzas) {
			add(-1, fmt.Sprintf("A %s's stanzas have %s lines; this poem's have %s.", f.Name, joinInts(f.Stanzas), joinInts(got)), "warning")
		}
	}
	if f.StanzaLines > 0 {
		for i, st := range sc.Stanzas {
			if len(st) != f.StanzaLines {
				first := 0
				for j := 0; j < i; j++ {
					first += len(sc.Stanzas[j])
				}
				add(first, fmt.Sprintf("This stanza has %d lines; a %s's have %d.", len(st), f.Name, f.StanzaLines), "warning")
			}
		}
	}
	for i, l := range lines {
		if len(f.Syllables) > 0 {
			want := f.Syllables[i%len(f.Syllables)]
			if l.Syllables != want {
				add(i, fmt.Sprintf("Line %d has %d syllables; a %s's line %d has %d.", i+1, l.Syllables, f.Name, i%len(f.Syllables)+1, want), "warning")
			}
		}
		if f.Foot != "" {
			want := f.Feet
			if len(f.FeetByLine) > 0 {
				want = f.FeetByLine[i%len(f.FeetByLine)]
			}
			if footLen := footLength(f.Foot); footLen > 0 {
				l = scanLine(l.Text, want*footLen)
			}
			conf, feet := fitLine(l, f.Foot)
			if feet != want || conf < MinConfidence {
				msg := fmt.Sprintf("Line %d scans as %s (%d syllables, stresses %s), not %s.", i+1, l.Meter, l.Syllables, l.Stress, MeterName(f.Foot, want))
				if feet == want {
					msg = fmt.Sprintf("Line %d's stresses (%s) fit %s loosely.", i+1, l.Stress, MeterName(f.Foot, want))
				}
				add(i, msg, "warning")
			}
		}
	}
	for line, of := range f.Refrains {
		if line <= len(lines) && of <= len(lines) && !sameLine(lines[line-1].Text, lines[of-1].Text) {
			add(line-1, fmt.Sprintf("Line %d is the refrain: it repeats line %d (%q).", line, of, strings.TrimSpace(lines[of-1].Text)), "warning")
		}
	}
	if len(f.Schemes) > 0 {
		out = append(out, checkScheme(lines, f)...)
	}
	if f.ChainRhyme {
		for s := 0; s+1 < len(sc.Stanzas); s++ {
			cur, next := sc.Stanzas[s], sc.Stanzas[s+1]
			if len(cur) == 3 && len(next) >= 1 && RhymeKind(cur[1].End, next[0].End) == "" {
				first := 0
				for j := 0; j <= s; j++ {
					first += len(sc.Stanzas[j])
				}
				add(first, fmt.Sprintf("Terza rima links each tercet's middle line to the next tercet's first and last: %q does not rhyme with %q.", next[0].End, cur[1].End), "warning")
			}
		}
	}
	if f.Unrhymed {
		for i := 1; i < len(lines); i++ {
			if k := RhymeKind(lines[i-1].End, lines[i].End); k == "perfect" {
				add(i, fmt.Sprintf("Blank verse is unrhymed, but lines %d and %d rhyme (%s, %s).", i, i+1, lines[i-1].End, lines[i].End), "warning")
			}
		}
	}
	if f.Sestina && len(sc.Stanzas) >= 2 && len(sc.Stanzas[0]) == 6 {
		ends := make([]string, 6)
		for i, l := range sc.Stanzas[0] {
			ends[i] = normal(l.End)
		}
		order := []int{5, 0, 4, 1, 3, 2}
		first := 6
		for s := 1; s < len(sc.Stanzas) && s < 6; s++ {
			next := make([]string, 6)
			for i, o := range order {
				next[i] = ends[o]
			}
			for i, l := range sc.Stanzas[s] {
				if i < 6 && normal(l.End) != next[i] {
					add(first+i, fmt.Sprintf("A sestina's stanza %d ends this line on %q (the 615243 turn of the stanza before).", s+1, next[i]), "warning")
				}
			}
			first += len(sc.Stanzas[s])
			ends = next
		}
	}
	if f.Ghazal && len(sc.Stanzas) > 0 && len(sc.Stanzas[0]) == 2 {
		radif := normal(sc.Stanzas[0][1].End)
		if normal(sc.Stanzas[0][0].End) != radif {
			add(0, fmt.Sprintf("A ghazal's first couplet ends both lines on its radif; this ends on %q and %q.", sc.Stanzas[0][0].End, sc.Stanzas[0][1].End), "warning")
		}
		first := 2
		for s := 1; s < len(sc.Stanzas); s++ {
			st := sc.Stanzas[s]
			if len(st) == 2 && normal(st[1].End) != radif {
				add(first+1, fmt.Sprintf("Each couplet of a ghazal closes on the radif %q.", radif), "warning")
			}
			first += len(st)
		}
	}
	return out
}

func footLength(foot string) int {
	for _, f := range Feet {
		if f.Name == foot {
			return len(f.Pattern)
		}
	}
	return 0
}

// fitLine fits a scanned line to a foot.
func fitLine(l Line, foot string) (float64, int) {
	for _, f := range Feet {
		if f.Name == foot {
			var mono []bool
			for _, w := range l.Words {
				for i := 0; i < w.Syllables; i++ {
					mono = append(mono, w.Syllables == 1)
				}
			}
			return fit(l.Stress, mono, f.Pattern)
		}
	}
	return 0, 0
}

// checkScheme checks the lines' end rhymes against the form's schemes,
// reporting against the scheme that departs least.
func checkScheme(lines []Line, f Form) []Departure {
	var best []Departure
	for _, raw := range f.Schemes {
		scheme := strings.ReplaceAll(raw, " ", "")
		var out []Departure
		first := map[int]int{}
		for i, l := range lines {
			var letter byte
			if f.StanzaLines > 0 {
				letter = scheme[i%len(scheme)]
			} else if i < len(scheme) {
				letter = scheme[i]
			} else {
				break
			}
			if letter == 'x' {
				continue
			}
			key := int(letter)
			if f.StanzaLines > 0 {
				// a stanza form's scheme starts again in every stanza
				key = i/len(scheme)*256 + int(letter)
			}
			j, seen := first[key]
			if !seen {
				first[key] = i
				continue
			}
			if RhymeKind(lines[j].End, l.End) == "" {
				out = append(out, Departure{Line: i + 1, Quote: l.Text, Severity: "warning",
					Message: fmt.Sprintf("Line %d should rhyme with line %d (%s, scheme %s): %q and %q do not.", i+1, j+1, string(letter), raw, l.End, lines[j].End)})
			}
		}
		if best == nil || len(out) < len(best) {
			best = out
			if len(out) == 0 {
				return nil
			}
		}
	}
	return best
}

func sameLine(a, b string) bool {
	return strings.Join(Words(strings.ToLower(a)), " ") == strings.Join(Words(strings.ToLower(b)), " ")
}

func joinInts(xs []int) string {
	s := make([]string, len(xs))
	for i, x := range xs {
		s[i] = fmt.Sprint(x)
	}
	return strings.Join(s, ", ")
}
