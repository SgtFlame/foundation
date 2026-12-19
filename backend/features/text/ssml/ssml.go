// Package ssml is narration (forge 170k-4): what a guided lesson says, in
// Axiom's own markup, never raw SSML. A narration is segments (a sentence
// or a cue's span, each synthesized on its own so an editor knows where
// each starts and a changed sentence makes one new clip), each a list of
// spans: text with marks (emphasis, rate, pitch, volume, say-as,
// pronounce) or a pause. Render is the only way SSML is made: it escapes
// every text, nests the marks validly, keeps a speaking style only where
// the voice lists it and adds the provider's dialect (Azure's
// mstts:express-as), as emailhtml.Render is the only way a marketing email
// is drawn.
package ssml

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Emphasis levels.
const (
	EmphasisReduced  = "reduced"
	EmphasisModerate = "moderate"
	EmphasisStrong   = "strong"
)

// Emphases are the emphasis levels.
var Emphases = []string{EmphasisReduced, EmphasisModerate, EmphasisStrong}

// SayAs are how a span may be read: its digits one by one, its letters,
// a date, a time, a telephone number, a number as a whole, an ordinal.
var SayAs = []string{"digits", "characters", "date", "time", "telephone", "cardinal", "ordinal"}

// Dialects of SSML a provider speaks.
const (
	// DialectAzure is Azure AI Speech's: styles as mstts:express-as.
	DialectAzure = "azure"
	// DialectPlain is the W3C's alone: no styles.
	DialectPlain = "plain"
)

// Limits.
const (
	MaxBreakMs = 5000
	// MaxSegmentChars is the most text one segment speaks.
	MaxSegmentChars = 2000
	MaxSegments     = 100
	// Percent bounds of rate, pitch and volume, relative to the voice's own.
	MinPercent = -50
	MaxPercent = 100
)

// Span is a run of text with its marks, or a pause (Break alone).
type Span struct {
	Text string `json:"text,omitempty"`
	// BreakMs is a pause of that long; a span with it holds no text.
	BreakMs  int    `json:"breakMs,omitempty"`
	Emphasis string `json:"emphasis,omitempty"`
	// Rate, Pitch and Volume are percent changes from the voice's own (-20
	// is a fifth slower), 0 for none.
	Rate   int    `json:"rate,omitempty"`
	Pitch  int    `json:"pitch,omitempty"`
	Volume int    `json:"volume,omitempty"`
	SayAs  string `json:"sayAs,omitempty"`
	// Alias is what is said in the text's place (SQL as "sequel").
	Alias string `json:"alias,omitempty"`
	// Phoneme is the text's pronunciation in IPA.
	Phoneme string `json:"phoneme,omitempty"`
}

// Segment is one clip's worth of narration.
type Segment struct {
	ID    string `json:"id"`
	Style string `json:"style,omitempty"`
	Spans []Span `json:"spans"`
}

// Narration is what a step says.
type Narration struct {
	Segments []Segment `json:"segments"`
}

// Word is a lexicon entry: a word said as Say wherever a narration has it.
type Word struct {
	Word string `json:"word"`
	Say  string `json:"say"`
}

// Voice is what Render needs of a voice.
type Voice struct {
	ID       string   `json:"id"`
	Language string   `json:"language"`
	Styles   []string `json:"styles,omitempty"`
}

// Problem is what is wrong with a narration, at a path like
// segments.1.spans.2.emphasis.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var styleRe = regexp.MustCompile(`^[a-z][a-z-]{0,39}$`)

// Check tells what is wrong with a narration: segment ids, empty segments,
// marks out of range, a span both a pause and text.
func Check(n Narration) []Problem {
	var ps []Problem
	add := func(path, f string, a ...any) { ps = append(ps, Problem{path, fmt.Sprintf(f, a...)}) }
	if len(n.Segments) > MaxSegments {
		add("segments", "a narration has at most %d segments", MaxSegments)
	}
	seen := map[string]bool{}
	for i, s := range n.Segments {
		p := fmt.Sprintf("segments.%d", i)
		if !idRe.MatchString(s.ID) {
			add(p+".id", "a segment's id is 1 to 64 letters, digits, - or _")
		} else if seen[s.ID] {
			add(p+".id", "the id %s is used twice", s.ID)
		}
		seen[s.ID] = true
		if s.Style != "" && !styleRe.MatchString(s.Style) {
			add(p+".style", "%q is not a speaking style", s.Style)
		}
		if strings.TrimSpace(PlainText(s)) == "" {
			add(p+".spans", "a segment says something")
		}
		if n := len([]rune(PlainText(s))); n > MaxSegmentChars {
			add(p+".spans", "a segment says at most %d characters (this has %d): split it", MaxSegmentChars, n)
		}
		for j, sp := range s.Spans {
			q := fmt.Sprintf("%s.spans.%d", p, j)
			if sp.BreakMs != 0 {
				if sp.BreakMs < 0 || sp.BreakMs > MaxBreakMs {
					add(q+".breakMs", "a pause is 1 to %d ms", MaxBreakMs)
				}
				if sp.Text != "" || sp.Emphasis != "" || sp.SayAs != "" || sp.Alias != "" || sp.Phoneme != "" {
					add(q, "a pause holds no text or marks")
				}
				continue
			}
			if sp.Emphasis != "" && !slices.Contains(Emphases, sp.Emphasis) {
				add(q+".emphasis", "emphasis is %s", strings.Join(Emphases, ", "))
			}
			if sp.SayAs != "" && !slices.Contains(SayAs, sp.SayAs) {
				add(q+".sayAs", "say-as is %s", strings.Join(SayAs, ", "))
			}
			for _, f := range []struct {
				name string
				v    int
			}{{"rate", sp.Rate}, {"pitch", sp.Pitch}, {"volume", sp.Volume}} {
				if f.v < MinPercent || f.v > MaxPercent {
					add(q+"."+f.name, "%s is %d%% to +%d%%", f.name, MinPercent, MaxPercent)
				}
			}
			if sp.Alias != "" && sp.Phoneme != "" {
				add(q, "a span is said as an alias or a phoneme, not both")
			}
			if (sp.Alias != "" || sp.Phoneme != "") && sp.SayAs != "" {
				add(q, "a pronounced span takes no say-as")
			}
		}
	}
	return ps
}

// PlainText is what a segment says, as captions show it: its texts (an
// alias's text, not what is said), pauses as nothing.
func PlainText(s Segment) string {
	var b strings.Builder
	for _, sp := range s.Spans {
		b.WriteString(sp.Text)
	}
	return b.String()
}

// Characters is how many characters a segment speaks, as providers bill
// them: its text, aliases counted as said.
func Characters(s Segment) int {
	n := 0
	for _, sp := range s.Spans {
		if sp.Alias != "" {
			n += len([]rune(sp.Alias))
		} else {
			n += len([]rune(sp.Text))
		}
	}
	return n
}

var xmlEsc = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func esc(s string) string {
	// drop control characters SSML refuses
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
	return xmlEsc.Replace(s)
}

func pct(v int) string {
	if v > 0 {
		return fmt.Sprintf("+%d%%", v)
	}
	return fmt.Sprintf("%d%%", v)
}

var langRe = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)
var voiceRe = regexp.MustCompile(`^[A-Za-z0-9:_.() -]{1,100}$`)

// Render is one segment as SSML for a voice, in a provider's dialect, with
// the lexicon's words said as written there. It refuses a narration Check
// refuses; a style the voice does not list is dropped (and in the plain
// dialect, every style).
func Render(s Segment, v Voice, dialect string, lexicon []Word) (string, error) {
	if ps := Check(Narration{Segments: []Segment{s}}); len(ps) > 0 {
		return "", fmt.Errorf("%s: %s", strings.TrimPrefix(ps[0].Path, "segments.0."), ps[0].Message)
	}
	if !voiceRe.MatchString(v.ID) {
		return "", fmt.Errorf("%q is not a voice", v.ID)
	}
	lang := v.Language
	if lang == "" {
		lang = "en-US"
	}
	if !langRe.MatchString(lang) {
		return "", fmt.Errorf("%q is not a language", lang)
	}
	azure := dialect == DialectAzure
	var b strings.Builder
	b.WriteString(`<speak version="1.0" xmlns="http://www.w3.org/2001/10/synthesis"`)
	if azure {
		b.WriteString(` xmlns:mstts="https://www.w3.org/2001/mstts"`)
	}
	fmt.Fprintf(&b, ` xml:lang="%s"><voice name="%s">`, lang, esc(v.ID))
	style := ""
	if azure && s.Style != "" && slices.Contains(v.Styles, s.Style) {
		style = s.Style
		fmt.Fprintf(&b, `<mstts:express-as style="%s">`, style)
	}
	for _, sp := range s.Spans {
		b.WriteString(span(sp, lexicon))
	}
	if style != "" {
		b.WriteString(`</mstts:express-as>`)
	}
	b.WriteString(`</voice></speak>`)
	return b.String(), nil
}

func span(sp Span, lexicon []Word) string {
	if sp.BreakMs > 0 {
		return fmt.Sprintf(`<break time="%dms"/>`, sp.BreakMs)
	}
	var inner string
	switch {
	case sp.Alias != "":
		inner = fmt.Sprintf(`<sub alias="%s">%s</sub>`, esc(sp.Alias), esc(sp.Text))
	case sp.Phoneme != "":
		inner = fmt.Sprintf(`<phoneme alphabet="ipa" ph="%s">%s</phoneme>`, esc(sp.Phoneme), esc(sp.Text))
	case sp.SayAs != "":
		inner = fmt.Sprintf(`<say-as interpret-as="%s">%s</say-as>`, sp.SayAs, esc(sp.Text))
	default:
		inner = withLexicon(sp.Text, lexicon)
	}
	if sp.Emphasis != "" {
		inner = fmt.Sprintf(`<emphasis level="%s">%s</emphasis>`, sp.Emphasis, inner)
	}
	if sp.Rate != 0 || sp.Pitch != 0 || sp.Volume != 0 {
		var attrs []string
		if sp.Rate != 0 {
			attrs = append(attrs, `rate="`+pct(sp.Rate)+`"`)
		}
		if sp.Pitch != 0 {
			attrs = append(attrs, `pitch="`+pct(sp.Pitch)+`"`)
		}
		if sp.Volume != 0 {
			attrs = append(attrs, `volume="`+pct(sp.Volume)+`"`)
		}
		inner = `<prosody ` + strings.Join(attrs, " ") + `>` + inner + `</prosody>`
	}
	return inner
}

// withLexicon escapes text, saying each lexicon word (whole words, case
// as written) as its entry says.
func withLexicon(text string, lexicon []Word) string {
	if len(lexicon) == 0 {
		return esc(text)
	}
	words := make([]string, 0, len(lexicon))
	say := map[string]string{}
	for _, w := range lexicon {
		if w.Word != "" && w.Say != "" {
			words = append(words, regexp.QuoteMeta(w.Word))
			say[w.Word] = w.Say
		}
	}
	if len(words) == 0 {
		return esc(text)
	}
	// longest first, so "Axiom Docs" wins over "Axiom"
	slices.SortFunc(words, func(a, b string) int { return len(b) - len(a) })
	re := regexp.MustCompile(`\b(` + strings.Join(words, "|") + `)\b`)
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringIndex(text, -1) {
		b.WriteString(esc(text[last:m[0]]))
		w := text[m[0]:m[1]]
		fmt.Fprintf(&b, `<sub alias="%s">%s</sub>`, esc(say[w]), esc(w))
		last = m[1]
	}
	b.WriteString(esc(text[last:]))
	return b.String()
}

// Hash names a segment's clip: the rendered SSML with the voice and the
// type that speaks it, so an unchanged segment is never synthesized again.
func Hash(rendered, voice, typeID, format string) string {
	h := sha256.Sum256([]byte(typeID + "\x00" + voice + "\x00" + format + "\x00" + rendered))
	return hex.EncodeToString(h[:16])
}

// Parse reads a narration from JSON.
func Parse(raw json.RawMessage) (Narration, error) {
	var n Narration
	if len(raw) == 0 {
		return n, nil
	}
	if err := json.Unmarshal(raw, &n); err != nil {
		return n, fmt.Errorf("not a narration: %v", err)
	}
	return n, nil
}

// FromText makes a narration of plain text, a segment per sentence (ids
// s1, s2…), for a narration typed without marks.
func FromText(text string) Narration {
	var n Narration
	for i, s := range Sentences(text) {
		n.Segments = append(n.Segments, Segment{ID: fmt.Sprintf("s%d", i+1), Spans: []Span{{Text: s}}})
	}
	return n
}

var sentenceEnd = regexp.MustCompile(`([.!?…]+["')\]]*)\s+`)

// Sentences splits text after each sentence's end.
func Sentences(text string) []string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return nil
	}
	var out []string
	last := 0
	for _, m := range sentenceEnd.FindAllStringSubmatchIndex(text, -1) {
		out = append(out, strings.TrimSpace(text[last:m[3]]))
		last = m[1]
	}
	if rest := strings.TrimSpace(text[last:]); rest != "" {
		out = append(out, rest)
	}
	return out
}
