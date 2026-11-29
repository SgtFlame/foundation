package prosemirror

import (
	"regexp"
	"strconv"
	"strings"
)

// FromMarkdown reads Markdown into a document (forge 35a-3: docs.create
// and the built-in templates): headings, paragraphs, bulleted, numbered
// and check lists (nested by indentation), block quotes, fenced code,
// rules, and in text bold, italic, strike-through, code and links, with
// backslash escapes. It reads what Markdown writes back the same, for
// those; anything else stays text. It is a small reader, not CommonMark:
// 35d-1 brings the full import.
func FromMarkdown(md string) Node {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	content := readBlocks(lines)
	if len(content) == 0 {
		content = []Node{{Type: "paragraph"}}
	}
	return Node{Type: "doc", Content: content}
}

var (
	headingLine = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	ruleLine    = regexp.MustCompile(`^\s{0,3}([-*_])(\s*[-*_]){2,}\s*$`)
	bulletLine  = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	orderedLine = regexp.MustCompile(`^(\s*)(\d{1,9})[.)]\s+(.*)$`)
	taskText    = regexp.MustCompile(`^\[([ xX])\]\s+(.*)$`)
	fenceLine   = regexp.MustCompile("^\\s*(```+|~~~+)\\s*([\\w+-]*)\\s*$")
)

func readBlocks(lines []string) []Node {
	var out []Node
	for i := 0; i < len(lines); {
		line := lines[i]
		switch {
		case strings.TrimSpace(line) == "":
			i++
		case fenceLine.MatchString(line):
			m := fenceLine.FindStringSubmatch(line)
			var code []string
			i++
			for i < len(lines) && strings.TrimSpace(lines[i]) != m[1] {
				code = append(code, lines[i])
				i++
			}
			i++ // the closing fence
			n := Node{Type: "codeBlock", Attrs: map[string]any{"language": m[2]}}
			if text := strings.Join(code, "\n"); text != "" {
				n.Content = []Node{{Type: "text", Text: text}}
			}
			out = append(out, n)
		case headingLine.MatchString(line):
			m := headingLine.FindStringSubmatch(line)
			out = append(out, Node{Type: "heading", Attrs: map[string]any{"level": float64(len(m[1]))}, Content: readInline(m[2])})
			i++
		case ruleLine.MatchString(line):
			out = append(out, Node{Type: "horizontalRule"})
			i++
		case strings.HasPrefix(strings.TrimLeft(line, " "), ">"):
			var quoted []string
			for i < len(lines) && strings.HasPrefix(strings.TrimLeft(lines[i], " "), ">") {
				q := strings.TrimPrefix(strings.TrimLeft(lines[i], " "), ">")
				quoted = append(quoted, strings.TrimPrefix(q, " "))
				i++
			}
			out = append(out, Node{Type: "blockquote", Content: orParagraph(readBlocks(quoted))})
		case bulletLine.MatchString(line) || orderedLine.MatchString(line):
			var n Node
			n, i = readList(lines, i)
			out = append(out, n)
		case isTableStart(lines, i):
			var n Node
			n, i = readTable(lines, i)
			out = append(out, n)
		default:
			var para []string
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" && !startsBlock(lines[i]) {
				para = append(para, strings.TrimSpace(lines[i]))
				i++
			}
			out = append(out, Node{Type: "paragraph", Content: readInline(joinBreaks(para))})
		}
	}
	return out
}

// joinBreaks joins a paragraph's lines, a line ending in a backslash being
// a hard break (as Markdown writes one).
func joinBreaks(lines []string) string {
	return strings.Join(lines, "\n")
}

// A table (forge 35b-5: *Make a table*) is a row of cells between pipes,
// then a line of dashes, then rows; its first row is the header.
var tableRule = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)

func isTableStart(lines []string, i int) bool {
	return i+1 < len(lines) && strings.Contains(lines[i], "|") && strings.Contains(lines[i+1], "-") && tableRule.MatchString(lines[i+1])
}

func readTable(lines []string, i int) (Node, int) {
	row := func(line string, cell string) Node {
		line = strings.TrimSpace(line)
		line = strings.TrimSuffix(strings.TrimPrefix(line, "|"), "|")
		var cells []string
		var b strings.Builder
		for j := 0; j < len(line); j++ {
			switch {
			case line[j] == '\\' && j+1 < len(line) && line[j+1] == '|':
				b.WriteByte('|')
				j++
			case line[j] == '|':
				cells = append(cells, b.String())
				b.Reset()
			default:
				b.WriteByte(line[j])
			}
		}
		cells = append(cells, b.String())
		out := Node{Type: "tableRow"}
		for _, c := range cells {
			p := Node{Type: "paragraph", Content: readInline(strings.TrimSpace(c))}
			out.Content = append(out.Content, Node{Type: cell, Content: []Node{p}})
		}
		return out
	}
	table := Node{Type: "table", Content: []Node{row(lines[i], "tableHeader")}}
	width := len(table.Content[0].Content)
	i += 2
	for i < len(lines) && strings.TrimSpace(lines[i]) != "" && strings.Contains(lines[i], "|") {
		r := row(lines[i], "tableCell")
		for len(r.Content) < width {
			r.Content = append(r.Content, Node{Type: "tableCell", Content: []Node{{Type: "paragraph"}}})
		}
		table.Content = append(table.Content, Node{Type: "tableRow", Content: r.Content[:width]})
		i++
	}
	return table, i
}

func startsBlock(line string) bool {
	return headingLine.MatchString(line) || ruleLine.MatchString(line) || fenceLine.MatchString(line) ||
		bulletLine.MatchString(line) || orderedLine.MatchString(line) || strings.HasPrefix(strings.TrimLeft(line, " "), ">")
}

func orParagraph(nodes []Node) []Node {
	if len(nodes) == 0 {
		return []Node{{Type: "paragraph"}}
	}
	return nodes
}

func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// readList reads one list from lines[i], its items' deeper lines nested.
func readList(lines []string, i int) (Node, int) {
	base := indentOf(lines[i])
	ordered := !bulletLine.MatchString(lines[i])
	list := Node{Type: "bulletList"}
	if ordered {
		m := orderedLine.FindStringSubmatch(lines[i])
		start, _ := strconv.Atoi(m[2])
		list = Node{Type: "orderedList", Attrs: map[string]any{"start": float64(start)}}
	} else if m := bulletLine.FindStringSubmatch(lines[i]); taskText.MatchString(m[2]) {
		list.Type = "taskList"
	}
	for i < len(lines) {
		line := lines[i]
		var text string
		switch {
		case !ordered && bulletLine.MatchString(line) && indentOf(line) == base:
			text = bulletLine.FindStringSubmatch(line)[2]
		case ordered && orderedLine.MatchString(line) && indentOf(line) == base:
			text = orderedLine.FindStringSubmatch(line)[3]
		default:
			return list, i
		}
		item := Node{Type: "listItem"}
		if list.Type == "taskList" {
			item.Type = "taskItem"
			checked := false
			if m := taskText.FindStringSubmatch(text); m != nil {
				checked, text = m[1] != " ", m[2]
			}
			item.Attrs = map[string]any{"checked": checked}
		}
		i++
		// The item's later lines: deeper ones, and blank lines before them
		var more []string
		for i < len(lines) {
			if strings.TrimSpace(lines[i]) == "" {
				if i+1 < len(lines) && indentOf(lines[i+1]) > base && strings.TrimSpace(lines[i+1]) != "" {
					more = append(more, "")
					i++
					continue
				}
				break
			}
			if indentOf(lines[i]) <= base {
				break
			}
			more = append(more, lines[i])
			i++
		}
		item.Content = append([]Node{{Type: "paragraph", Content: readInline(text)}}, readBlocks(dedent(more))...)
		list.Content = append(list.Content, item)
		if i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			// A blank line ends a tight list unless an item follows
			if i+1 < len(lines) && indentOf(lines[i+1]) == base && (bulletLine.MatchString(lines[i+1]) || orderedLine.MatchString(lines[i+1])) {
				i++
				continue
			}
			return list, i
		}
	}
	return list, i
}

func dedent(lines []string) []string {
	least := -1
	for _, l := range lines {
		if strings.TrimSpace(l) != "" && (least < 0 || indentOf(l) < least) {
			least = indentOf(l)
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if len(l) >= least && least > 0 {
			out[i] = l[least:]
		} else {
			out[i] = strings.TrimLeft(l, " ")
		}
	}
	return out
}

// readInline reads a line of text with its marks.
func readInline(s string) []Node {
	var out []Node
	add := func(text string, marks []Mark) {
		if text == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].Type == "text" && sameMarks(out[n-1].Marks, marks) {
			out[n-1].Text += text
			return
		}
		out = append(out, Node{Type: "text", Text: text, Marks: marks})
	}
	inline(s, nil, add, func() { out = append(out, Node{Type: "hardBreak"}) })
	return out
}

var linkAt = regexp.MustCompile(`^\[((?:\\.|[^\]\\])*)\]\(([^)\s]*)\)`)

func inline(s string, marks []Mark, add func(string, []Mark), hardBreak func()) {
	var text strings.Builder
	flush := func() { add(text.String(), marks); text.Reset() }
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && s[i+1] == '\n':
			flush()
			hardBreak()
			i += 2
		case c == '\\' && i+1 < len(s):
			text.WriteByte(s[i+1])
			i += 2
		case c == '\n':
			text.WriteByte(' ')
			i++
		case c == '`':
			n := run(s[i:], '`')
			if end := strings.Index(s[i+n:], strings.Repeat("`", n)); end >= 0 {
				flush()
				code := s[i+n : i+n+end]
				if len(code) > 1 && code[0] == ' ' && code[len(code)-1] == ' ' {
					code = code[1 : len(code)-1]
				}
				add(code, withMark(marks, Mark{Type: "code"}))
				i += n + end + n
				continue
			}
			text.WriteString(s[i : i+n])
			i += n
		case c == '[':
			if m := linkAt.FindStringSubmatch(s[i:]); m != nil {
				flush()
				inline(m[1], withMark(marks, Mark{Type: "link", Attrs: map[string]any{"href": strings.ReplaceAll(m[2], "%20", " ")}}), add, hardBreak)
				i += len(m[0])
				continue
			}
			text.WriteByte(c)
			i++
		case c == '*' || c == '_' || c == '~':
			delim := string(c)
			if n := run(s[i:], c); n >= 2 {
				delim = s[i : i+2]
			}
			if c == '~' && len(delim) < 2 {
				text.WriteByte(c)
				i++
				continue
			}
			end := closing(s[i+len(delim):], delim)
			if end <= 0 {
				text.WriteString(delim)
				i += len(delim)
				continue
			}
			flush()
			typ := "italic"
			switch {
			case delim == "~~":
				typ = "strike"
			case len(delim) == 2:
				typ = "bold"
			}
			inline(s[i+len(delim):i+len(delim)+end], withMark(marks, Mark{Type: typ}), add, hardBreak)
			i += len(delim) + end + len(delim)
		default:
			text.WriteByte(c)
			i++
		}
	}
	flush()
}

// closing is where delim closes in s (not escaped, after some text), or -1.
func closing(s, delim string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if strings.HasPrefix(s[i:], delim) && i > 0 && s[i-1] != ' ' {
			if len(delim) == 1 && i+1 < len(s) && s[i+1] == delim[0] {
				i++ // a double delimiter inside a single one
				continue
			}
			return i
		}
	}
	return -1
}

func run(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

func withMark(marks []Mark, m Mark) []Mark {
	out := make([]Mark, 0, len(marks)+1)
	out = append(out, marks...)
	return append(out, m)
}

func sameMarks(a, b []Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || a[i].attr("href") != b[i].attr("href") {
			return false
		}
	}
	return true
}

func (m Mark) attr(name string) string {
	s, _ := m.Attrs[name].(string)
	return s
}
