package text

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Page kinds a technical page may be (forge 35f-2): the Diátaxis split,
// standard operating procedures, release notes and architecture decision
// records.
var PageKinds = []string{"tutorial", "howto", "reference", "explanation", "sop", "releaseNotes", "adr"}

// kindSections are the headings each kind expects, by words a heading
// holds (any one of a group's words), in plain words for the finding.
var kindSections = map[string][]struct {
	words []string
	name  string
}{
	"tutorial":     {{[]string{"before you begin", "prerequisite", "what you need"}, "Before you begin"}, {[]string{"next step", "what's next", "what next"}, "Next steps"}},
	"howto":        {{[]string{"step", "procedure", "how to"}, "Steps"}},
	"reference":    {},
	"explanation":  {},
	"sop":          {{[]string{"purpose"}, "Purpose"}, {[]string{"scope"}, "Scope"}, {[]string{"step", "procedure"}, "Steps"}},
	"releaseNotes": {{[]string{"new", "added", "feature"}, "New"}, {[]string{"fix", "changed", "change"}, "Fixed or Changed"}},
	"adr":          {{[]string{"status"}, "Status"}, {[]string{"context"}, "Context"}, {[]string{"decision"}, "Decision"}, {[]string{"consequence"}, "Consequences"}},
}

var (
	headingLine  = regexp.MustCompile(`(?m)^(#{1,6})[ \t]+(.+?)[ \t]*#*$`)
	numberedLine = regexp.MustCompile(`(?m)^[ \t]*\d+[.)][ \t]+(.+)$`)
	futureRe     = regexp.MustCompile(`(?i)\b(will|shall)\s+(?:be\s+|then\s+)?\w+`)
	thirdUserRe  = regexp.MustCompile(`(?i)\b(the user|users|the reader|the operator)\s+(should|must|can|will|needs? to|may)\b`)
	firstRe      = regexp.MustCompile(`(?i)\b(we|let's|let us|our)\b`)
	codeFence    = regexp.MustCompile("(?s)```.*?```")
)

// masked is s with fenced code blanked out (same length), so checks skip
// code but offsets still point into s.
func masked(s string) string {
	return codeFence.ReplaceAllStringFunc(s, func(m string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, m)
	})
}

// TechnicalStyle checks a technical page's Markdown against a plain house
// style (forge 35f-2): headings in sentence case, the reader as "you",
// present tense, and one idea per step (a numbered item of one sentence).
// Kinds: heading, person, tense, step.
func TechnicalStyle(md string) []Finding {
	s := masked(md)
	var out []Finding
	for _, m := range headingLine.FindAllStringSubmatchIndex(s, -1) {
		h := s[m[4]:m[5]]
		if titleCased(h) {
			out = append(out, Finding{Kind: "heading", Quote: h, Start: m[4], End: m[5], Message: fmt.Sprintf("Write the heading in sentence case: %q", sentenceCase(h))})
		}
	}
	for _, m := range thirdUserRe.FindAllStringIndex(s, -1) {
		out = append(out, Finding{Kind: "person", Quote: s[m[0]:m[1]], Start: m[0], End: m[1], Message: "Speak to the reader as you"})
	}
	for _, m := range firstRe.FindAllStringIndex(s, -1) {
		out = append(out, Finding{Kind: "person", Quote: s[m[0]:m[1]], Start: m[0], End: m[1], Message: "Leave out we and our: say what the reader does, or what the system does"})
	}
	for _, m := range futureRe.FindAllStringIndex(s, -1) {
		out = append(out, Finding{Kind: "tense", Quote: s[m[0]:m[1]], Start: m[0], End: m[1], Message: "Use the present tense: say what happens, not what will happen"})
	}
	for _, m := range numberedLine.FindAllStringSubmatchIndex(s, -1) {
		item := s[m[2]:m[3]]
		if len(sentences(item)) > 2 {
			out = append(out, Finding{Kind: "step", Quote: item, Start: m[2], End: m[3], Message: "Keep one idea per step: split this step, or move the explanation out of it"})
		}
	}
	sortFindings(out)
	return out
}

// KindCheck checks a page's Markdown against its kind (forge 35f-2): the
// sections the kind expects, and for a how-to and an SOP numbered steps
// and no long background before them. Kind section; an unknown kind
// checks nothing.
func KindCheck(md, kind string) []Finding {
	expected, ok := kindSections[kind]
	if !ok {
		return nil
	}
	s := masked(md)
	var heads []string
	for _, m := range headingLine.FindAllStringSubmatch(s, -1) {
		heads = append(heads, strings.ToLower(m[2]))
	}
	var out []Finding
	first := firstLine(md)
	for _, e := range expected {
		found := false
		for _, h := range heads {
			for _, w := range e.words {
				if strings.Contains(h, w) {
					found = true
				}
			}
		}
		if !found {
			out = append(out, Finding{Kind: "section", Quote: first, Start: 0, End: len(first), Message: fmt.Sprintf("A %s has a %s section: add one", kindName(kind), e.name)})
		}
	}
	if kind == "howto" || kind == "sop" {
		steps := numberedLine.FindStringIndex(s)
		if steps == nil {
			out = append(out, Finding{Kind: "section", Quote: first, Start: 0, End: len(first), Message: fmt.Sprintf("A %s's steps are a numbered list", kindName(kind))})
		} else if before := len(wordRe.FindAllString(s[:steps[0]], -1)); kind == "howto" && before > 150 {
			out = append(out, Finding{Kind: "section", Quote: first, Start: 0, End: len(first), Message: fmt.Sprintf("A how-to starts its steps soon: %d words come before them; move the background to an explanation page", before)})
		}
	}
	return out
}

func kindName(kind string) string {
	switch kind {
	case "howto":
		return "how-to"
	case "sop":
		return "standard operating procedure"
	case "releaseNotes":
		return "release note"
	case "adr":
		return "decision record"
	}
	return kind
}

func firstLine(md string) string {
	line, _, _ := strings.Cut(strings.TrimLeft(md, "\n"), "\n")
	return strings.TrimSpace(line)
}

// titleCased says whether a heading capitalizes two or more words after
// its first that are not acronyms, names with inner capitals, or code.
func titleCased(h string) bool {
	words := strings.Fields(h)
	caps := 0
	for i, w := range words {
		if i == 0 || strings.ContainsAny(w, "`_/.") {
			continue
		}
		r := []rune(strings.Trim(w, `"'()[]:,`))
		if len(r) < 2 || !unicode.IsUpper(r[0]) {
			continue
		}
		inner := false
		for _, c := range r[1:] {
			if unicode.IsUpper(c) || unicode.IsDigit(c) {
				inner = true
			}
		}
		if !inner {
			caps++
		}
	}
	return caps >= 2
}

func sentenceCase(h string) string {
	words := strings.Fields(h)
	for i, w := range words {
		if i == 0 {
			continue
		}
		r := []rune(w)
		inner := false
		for _, c := range r[1:] {
			if unicode.IsUpper(c) {
				inner = true
			}
		}
		if len(r) > 1 && unicode.IsUpper(r[0]) && !inner {
			r[0] = unicode.ToLower(r[0])
			words[i] = string(r)
		}
	}
	return strings.Join(words, " ")
}

func sortFindings(f []Finding) {
	for i := 1; i < len(f); i++ {
		for j := i; j > 0 && f[j].Start < f[j-1].Start; j-- {
			f[j], f[j-1] = f[j-1], f[j]
		}
	}
}
