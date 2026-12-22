package text

import (
	"regexp"
	"strings"
)

// Reply is an email's plain text in two parts (forge 60c): what its writer
// wrote, and the earlier messages their mail program quoted below it, from
// the line introducing them (On … wrote:, Original Message, a From/Sent
// block, or a run of > lines). Answers written between quoted lines, and a
// message that is nothing but a quote, are kept whole in written.
func Reply(s string) (written, quoted string) {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n")
	cut := quoteStart(lines)
	written = strings.TrimSpace(strings.Join(lines[:cut], "\n"))
	if written == "" {
		return strings.TrimSpace(strings.Join(lines, "\n")), ""
	}
	return written, strings.TrimSpace(strings.Join(lines[cut:], "\n"))
}

var (
	// onWrote is the line most programs put above a quote; it may be
	// wrapped over up to three lines.
	onWrote  = regexp.MustCompile(`(?i)^on\b.{4,300}\bwrote:$`)
	original = regexp.MustCompile(`(?i)^-{2,}\s*(original message|ursprüngliche nachricht|message d'origine|mensaje original|messaggio originale)\s*-{2,}$`)
	// quotedHeader is a line of the block Outlook puts above a quote.
	quotedHeader = regexp.MustCompile(`(?i)^\*?(from|sent|date|to|cc|subject|von|gesendet|an|betreff|de|envoyé|à|objet|enviado|para|asunto)\s*:\*?\s*\S`)
	from         = regexp.MustCompile(`(?i)^\*?(from|von|de)\s*:\*?\s*\S`)
)

// quoteStart is the line the quoted messages start at, len(lines) for none.
func quoteStart(lines []string) int {
	for i := range lines {
		line := strings.TrimSpace(lines[i])
		switch {
		case line == "":
			continue
		case original.MatchString(line), wrote(lines, i), headers(lines, i):
			// A rule above it belongs to it
			for j := i - 1; j >= 0; j-- {
				if t := strings.TrimSpace(lines[j]); t != "" && strings.Trim(t, "_-") != "" {
					break
				} else if t != "" {
					i = j
				}
			}
			return i
		case strings.HasPrefix(line, ">") && onlyQuotes(lines[i:]):
			// Whatever introduces it, in any language, ends with a colon
			for j := i - 1; j >= 0 && j >= i-3; j-- {
				t := strings.TrimSpace(lines[j])
				if t == "" {
					continue
				}
				if !strings.HasSuffix(t, ":") {
					break
				}
				for j > 0 && strings.TrimSpace(lines[j-1]) != "" && i-j < 3 {
					j--
				}
				return j
			}
			return i
		}
	}
	return len(lines)
}

func wrote(lines []string, i int) bool {
	at := strings.TrimSpace(lines[i])
	if len(at) < 2 || !strings.EqualFold(at[:2], "on") {
		return false
	}
	for n := 1; ; n++ {
		if onWrote.MatchString(at) {
			// Answers between the quoted lines keep them
			return !answered(lines[i+n:])
		}
		if n == 3 || i+n >= len(lines) || strings.TrimSpace(lines[i+n]) == "" {
			return false
		}
		at += " " + strings.TrimSpace(lines[i+n])
	}
}

// answered says whether lines quote with > and have text after a quote.
func answered(lines []string) bool {
	quotes := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, ">") {
			quotes = true
		} else if t == "--" {
			return false
		} else if quotes && t != "" {
			return true
		}
	}
	return false
}

func headers(lines []string, i int) bool {
	if !from.MatchString(strings.TrimSpace(lines[i])) {
		return false
	}
	n := 0
	for _, l := range lines[i:] {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if !quotedHeader.MatchString(t) {
			break
		}
		n++
	}
	return n >= 3
}

func onlyQuotes(lines []string) bool {
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "--" { // a signature after the quote
			return true
		}
		if t != "" && !strings.HasPrefix(t, ">") {
			return false
		}
	}
	return true
}

var (
	inlineMarks = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "[", `\[`, "]", `\]`, "<", `\<`, "|", `\|`, "~~", `\~\~`)
	typedMarks  = regexp.MustCompile(`^(#{1,6}(\s|$)|[-+=]{2,}\s*$|[-+](\s|$)|>)`)
	numbered    = regexp.MustCompile(`^(\d{1,9})([.)])(\s|$)`)
	loose       = regexp.MustCompile(`(^|[^\pL\pN_])(_+)|(_+)($|[^\pL\pN_])`)
	address     = regexp.MustCompile(`https?://[^\s<>"]+`)
)

// FromPlain is a plain text as Markdown that reads as it was written
// (forge 60c): nothing in it becomes a heading, a list, an image or a tag,
// and its line breaks stay. An address stays one that can be clicked.
func FromPlain(s string) string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}
		var b strings.Builder
		at := 0
		for _, u := range address.FindAllStringIndex(l, -1) {
			b.WriteString(escape(l[at:u[0]]))
			b.WriteString(l[u[0]:u[1]])
			at = u[1]
		}
		b.WriteString(escape(l[at:]))
		line := b.String()
		if m := numbered.FindStringSubmatch(line); m != nil {
			line = m[1] + `\` + line[len(m[1]):]
		} else if typedMarks.MatchString(line) {
			line = `\` + line
		}
		if i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" {
			line += "  "
		}
		out = append(out, line)
	}
	return strings.TrimRight(strings.Join(out, "\n"), "\n ")
}

func escape(s string) string {
	return loose.ReplaceAllStringFunc(inlineMarks.Replace(s), func(m string) string { return strings.ReplaceAll(m, "_", `\_`) })
}
