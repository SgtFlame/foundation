package text

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Plain is a Markdown text as one line of plain text, for where Markdown is
// not drawn: a notification, a push, an email's subject. Links keep their
// label, images their alt text and code its characters; emphasis, heading,
// quote, bullet and code marks go, as do citation markers ([1], [2, 3]).
// The marks are taken out first and the text cut after, so none is left
// halved: past max characters it ends with "…". 0 does not cut.
func Plain(md string, max int) string {
	var b strings.Builder
	fence := ""
	for _, line := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if f := fenceOf(trimmed); f != "" {
			switch {
			case fence == "":
				fence = f
				continue
			case strings.HasPrefix(trimmed, fence) && strings.TrimLeft(trimmed, fence[:1]) == "":
				fence = ""
				continue
			}
		}
		b.WriteByte('\n')
		if fence != "" {
			b.WriteString(line)
			continue
		}
		b.WriteString(plainInline([]rune(unmarkLine(trimmed))))
	}
	return shorten(strings.Join(strings.Fields(b.String()), " "), max)
}

var (
	lineMarks = regexp.MustCompile(`^(?:>\s?|#{1,6}(?:\s+|$)|[-*+]\s+(?:\[[ xX]\]\s+)?)`)
	ruleLine  = regexp.MustCompile(`^(?:(?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,}|\|?(?:\s*:?-{3,}:?\s*\|)+(?:\s*:?-{3,}:?\s*)?)$`)
	citation  = regexp.MustCompile(`^\[\d{1,3}(?:\s*,\s*\d{1,3})*\]`)
	autolink  = regexp.MustCompile(`^<((?:https?://|mailto:)[^\s<>]+)>`)
)

// unmarkLine takes a line's own marks off: quotes, headings, bullets and
// checkboxes, nested ones too. A rule or a table's separator is empty.
func unmarkLine(s string) string {
	for {
		if ruleLine.MatchString(s) {
			return ""
		}
		m := lineMarks.FindString(s)
		if m == "" {
			return s
		}
		s = strings.TrimSpace(s[len(m):])
	}
}

// plainInline takes the marks out of one line's text.
func plainInline(r []rune) string {
	var out []rune
	drop := emphasis(r)
	for i := 0; i < len(r); {
		switch c := r[i]; {
		case drop[i]:
			i++
		case c == '\\' && i+1 < len(r) && r[i+1] < 128 && (unicode.IsPunct(r[i+1]) || unicode.IsSymbol(r[i+1])):
			out = append(out, r[i+1])
			i += 2
		case c == '`':
			n := run(r, i)
			end := codeEnd(r, i, n)
			if end < 0 { // never closed: the marks go, the rest is read on
				i += n
				continue
			}
			out = append(out, r[i+n:end]...)
			i = end + n
		case c == '!' && i+1 < len(r) && r[i+1] == '[', c == '[':
			start := i
			if c == '!' {
				start++
			}
			if label, end, ok := link(r, start); ok {
				out = append(out, []rune(plainInline(label))...)
				i = end
				continue
			}
			if m := citation.FindString(string(r[i:min(i+40, len(r))])); m != "" {
				for len(out) > 0 && out[len(out)-1] == ' ' {
					out = out[:len(out)-1]
				}
				i += len(m)
				continue
			}
			out = append(out, c)
			i++
		case c == '<':
			if m := autolink.FindStringSubmatch(string(r[i:])); m != nil {
				out = append(out, []rune(m[1])...)
				i += utf8.RuneCountInString(m[0])
				continue
			}
			out = append(out, c)
			i++
		default:
			out = append(out, c)
			i++
		}
	}
	return string(out)
}

// run is how many times r[i] repeats from i.
func run(r []rune, i int) int {
	n := 1
	for i+n < len(r) && r[i+n] == r[i] {
		n++
	}
	return n
}

// codeEnd is where the n backticks opened at i are closed, or -1.
func codeEnd(r []rune, i, n int) int {
	for j := i + n; j < len(r); {
		if r[j] != '`' {
			j++
			continue
		}
		m := run(r, j)
		if m == n {
			return j
		}
		j += m
	}
	return -1
}

// link reads [label](address) or [[page|label]] at r[i], giving the label
// and where the link ends. An address the text was cut inside of (no space
// and no closing bracket up to its end) ends with it.
func link(r []rune, i int) ([]rune, int, bool) {
	if i+1 < len(r) && r[i+1] == '[' {
		for j := i + 2; j+1 < len(r); j++ {
			if r[j] == ']' && r[j+1] == ']' {
				label := r[i+2 : j]
				for k, c := range label {
					if c == '|' {
						label = label[k+1:]
						break
					}
				}
				return label, j + 2, len(label) > 0
			}
		}
	}
	depth := 0
	for j := i; j < len(r); j++ {
		switch r[j] {
		case '\\':
			j++
		case '[':
			depth++
		case ']':
			if depth--; depth > 0 {
				continue
			}
			if j+1 >= len(r) || r[j+1] != '(' {
				return nil, 0, false
			}
			label, parens := r[i+1:j], 0
			for k := j + 1; k < len(r); k++ {
				if r[k] == '(' {
					parens++
				} else if r[k] == ')' {
					if parens--; parens == 0 {
						return label, k + 1, true
					}
				}
			}
			if strings.ContainsAny(string(r[j+1:]), " \t") {
				return nil, 0, false
			}
			return label, len(r), true
		}
	}
	return nil, 0, false
}

// emphasis says which characters are emphasis marks: *, _ and ~ in pairs,
// and a doubled one beside a word whose partner was cut off. A lone * or _
// (2 * 3, snake_case) is text. Code spans and links' addresses hold none.
func emphasis(r []rune) []bool {
	drop := make([]bool, len(r))
	type mark struct{ at, n int }
	var opened []mark
	word := func(i int) bool {
		return i >= 0 && i < len(r) && (unicode.IsLetter(r[i]) || unicode.IsNumber(r[i]))
	}
	space := func(i int) bool { return i < 0 || i >= len(r) || unicode.IsSpace(r[i]) }
	take := func(at, n int) {
		for k := range n {
			drop[at+k] = true
		}
	}
	for i := 0; i < len(r); {
		switch r[i] {
		case '\\':
			i += 2
			continue
		case '`':
			n := run(r, i)
			if end := codeEnd(r, i, n); end >= 0 {
				i = end + n
			} else {
				i += n
			}
			continue
		case '*', '_', '~':
		default:
			i++
			continue
		}
		n := run(r, i)
		opens, closes := !space(i+n), !space(i-1)
		if r[i] == '_' { // never inside a word
			opens, closes = opens && !word(i-1), closes && !word(i+n)
		}
		left := n
		if closes && !(r[i] == '~' && n < 2) {
			for k := len(opened) - 1; k >= 0 && left > 0; k-- {
				o := &opened[k]
				if r[o.at] != r[i] {
					continue
				}
				m := min(o.n, left)
				o.n -= m
				take(o.at+o.n, m)
				take(i+n-left, m)
				left -= m
				if o.n == 0 {
					opened = append(opened[:k], opened[k+1:]...)
				}
			}
		}
		if left > 0 && opens && !(r[i] == '~' && n < 2) {
			opened = append(opened, mark{i + n - left, left})
		}
		i += n
	}
	for _, o := range opened {
		if o.n >= 2 && !(word(o.at-1) && word(o.at+o.n)) {
			take(o.at, o.n)
		}
	}
	return drop
}

// shorten keeps max characters and an ellipsis, never parting an accent or a
// joined emoji from what it belongs to.
func shorten(s string, max int) string {
	r := []rune(s)
	if max <= 0 || len(r) <= max {
		return s
	}
	joins := func(c rune) bool {
		return c == '\u200d' || unicode.Is(unicode.Mn, c) || unicode.Is(unicode.Me, c) || (c >= 0x1f3fb && c <= 0x1f3ff)
	}
	end := max
	for end > 0 && (joins(r[end]) || r[end-1] == '\u200d') {
		end--
	}
	if end == 0 {
		end = max
	}
	return strings.TrimRightFunc(string(r[:end]), unicode.IsSpace) + "…"
}
