// Package docx reads and writes Word documents (forge 35d-1) as the
// ProseMirror documents of `document` Volume files (text/prosemirror):
// headings, paragraphs and their alignment, lists, tables with merged
// cells, images, links, footnotes, headers and footers with the page
// setup, comments (by the text they quote) and tracked changes (as
// suggestion marks). It is a small reader and writer over archive/zip and
// encoding/xml for that subset (35d-1 question 2), not a lossless one.
//
// A DOCX comes from strangers, so a server reads one only in a child
// process (ChildReader); Write runs in process on a document it trusts.
package docx

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

// Limits on what Read takes.
const (
	// MaxBytes is the largest DOCX file read.
	MaxBytes = 32 << 20
	// MaxUnzipped is how much its parts may hold once inflated, together:
	// a zip bomb stops here.
	MaxUnzipped = 128 << 20
	// MaxImageBytes is the largest image kept (as a data URL); a larger one
	// is dropped with a warning.
	MaxImageBytes = 4 << 20
	// MaxImagesBytes is what all the images kept may hold together.
	MaxImagesBytes = 16 << 20
)

// ErrTooLarge is returned for a file over MaxBytes or MaxUnzipped.
var ErrTooLarge = errors.New("the Word document is too large to read")

// ErrNotDocx is wrapped by errors for a file that is not a Word document.
var ErrNotDocx = errors.New("not a Word document")

// Comment is a comment of a Word document: who wrote it, when, its text,
// and the text it was made on (empty for a comment on nothing).
type Comment struct {
	ID     string `json:"id"`
	Author string `json:"author,omitempty"`
	Date   string `json:"date,omitempty"`
	Text   string `json:"text"`
	Quote  string `json:"quote,omitempty"`
	Thread string `json:"thread,omitempty"` // a reply's first comment, when the file says
}

// Result is a Word document read: the document file
// ({format: 1, doc}), its comments and what could not be kept.
type Result struct {
	File     json.RawMessage `json:"file"`
	Title    string          `json:"title,omitempty"`
	Comments []Comment       `json:"comments,omitempty"`
	Warnings []string        `json:"warnings,omitempty"`
}

type rel struct {
	target   string
	external bool
}

type reader struct {
	files     map[string]*zip.File
	unzipped  int64
	budget    int
	rels      map[string]map[string]rel // by part, then id
	styles    map[string]style
	numbering map[string]map[int]bool // numId → level → ordered
	footnotes map[string]string
	warned    map[string]bool
	warnings  []string
	images    int
	// comments being read: which are open and the text they quote
	open   map[string]bool
	quotes map[string]*strings.Builder
}

type style struct {
	name    string // lower case
	outline int    // 1-based heading level from w:outlineLvl, 0 when none
	based   string
	numID   string // a list style's numbering
	ilvl    int
}

// Read reads a Word document.
func Read(raw []byte) (Result, error) {
	if len(raw) > MaxBytes {
		return Result{}, ErrTooLarge
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrNotDocx, err)
	}
	r := &reader{files: map[string]*zip.File{}, budget: maxElements, rels: map[string]map[string]rel{}, warned: map[string]bool{},
		open: map[string]bool{}, quotes: map[string]*strings.Builder{}}
	if len(z.File) > 10000 {
		return Result{}, fmt.Errorf("%w: too many parts", ErrNotDocx)
	}
	for _, f := range z.File {
		r.files[strings.TrimPrefix(f.Name, "/")] = f
	}
	main := r.mainPart()
	if main == "" {
		return Result{}, fmt.Errorf("%w: it has no main document part", ErrNotDocx)
	}
	doc, err := r.part(main)
	if err != nil {
		return Result{}, err
	}
	if doc == nil || doc.path("document", "body") == nil {
		return Result{}, fmt.Errorf("%w: its main part has no body", ErrNotDocx)
	}
	r.readStyles(path.Dir(main))
	r.readNumbering(path.Dir(main))
	r.readFootnotes(main)
	body := doc.path("document", "body")
	content := r.blocks(main, body.Kids)
	if len(content) == 0 {
		content = []prosemirror.Node{{Type: "paragraph"}}
	}
	root := prosemirror.Node{Type: "doc", Content: content}
	if attrs := r.section(main, body.kid("sectPr")); len(attrs) > 0 {
		root.Attrs = attrs
	}
	comments := r.readComments(main)
	file, err := json.Marshal(prosemirror.File{Format: prosemirror.Format, Doc: root})
	if err != nil {
		return Result{}, err
	}
	res := Result{File: file, Title: r.title(), Comments: comments, Warnings: r.warnings}
	if r.unzipped > MaxUnzipped {
		return Result{}, ErrTooLarge
	}
	return res, nil
}

func (r *reader) warn(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	if !r.warned[s] {
		r.warned[s] = true
		r.warnings = append(r.warnings, s)
	}
}

// read is one part's bytes, counted against MaxUnzipped.
func (r *reader) read(name string) ([]byte, error) {
	f := r.files[name]
	if f == nil {
		return nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotDocx, err)
	}
	defer rc.Close()
	left := MaxUnzipped - r.unzipped
	b, err := io.ReadAll(io.LimitReader(rc, left+1))
	r.unzipped += int64(len(b))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotDocx, err)
	}
	if r.unzipped > MaxUnzipped {
		return nil, ErrTooLarge
	}
	return b, nil
}

// part is one XML part's tree, nil when it is missing.
func (r *reader) part(name string) (*el, error) {
	b, err := r.read(name)
	if err != nil || b == nil {
		return nil, err
	}
	e, err := parse(bytes.NewReader(b), &r.budget)
	if err != nil {
		if errors.Is(err, errTooComplex) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrNotDocx, name, err)
	}
	return e, nil
}

// mainPart is the officeDocument part the package's relationships name.
func (r *reader) mainPart() string {
	rels := r.relsOf("")
	for _, rl := range rels {
		if strings.HasSuffix(rl.target, ".xml") && strings.Contains(rl.target, "document") {
			return rl.target
		}
	}
	if r.files["word/document.xml"] != nil {
		return "word/document.xml"
	}
	return ""
}

// relsOf is a part's relationships ("" for the package's), targets
// resolved against the part's folder.
func (r *reader) relsOf(part string) map[string]rel {
	if m, ok := r.rels[part]; ok {
		return m
	}
	m := map[string]rel{}
	r.rels[part] = m
	name := "_rels/.rels"
	dir := ""
	if part != "" {
		dir = path.Dir(part)
		name = path.Join(dir, "_rels", path.Base(part)+".rels")
	}
	e, err := r.part(name)
	if err != nil || e == nil {
		return m
	}
	for _, x := range e.all("Relationship") {
		t := x.val("Target")
		ext := strings.EqualFold(x.val("TargetMode"), "External")
		if !ext {
			if strings.HasPrefix(t, "/") {
				t = strings.TrimPrefix(t, "/")
			} else {
				t = path.Clean(path.Join(dir, t))
			}
		}
		m[x.val("Id")] = rel{target: t, external: ext}
	}
	return m
}

// partByType is the target of the main part's first relationship whose
// type ends in kind (styles, numbering, footnotes, comments).
func (r *reader) partByType(main, kind string) string {
	b, _ := r.read(path.Join(path.Dir(main), "_rels", path.Base(main)+".rels"))
	if b == nil {
		return ""
	}
	budget := maxElements
	e, err := parse(bytes.NewReader(b), &budget)
	if err != nil {
		return ""
	}
	for _, x := range e.all("Relationship") {
		if strings.HasSuffix(x.val("Type"), "/"+kind) {
			return path.Clean(path.Join(path.Dir(main), x.val("Target")))
		}
	}
	return ""
}

func (r *reader) readStyles(dir string) {
	r.styles = map[string]style{}
	e, _ := r.part(path.Join(dir, "styles.xml"))
	for _, s := range e.all("style") {
		st := style{name: strings.ToLower(s.kid("name").val("val")), based: s.kid("basedOn").val("val")}
		if o := s.path("pPr", "outlineLvl").val("val"); o != "" {
			if n, err := strconv.Atoi(o); err == nil && n < 9 {
				st.outline = n + 1
			}
		}
		if np := s.path("pPr", "numPr"); np != nil {
			st.numID = np.kid("numId").val("val")
			st.ilvl, _ = strconv.Atoi(np.kid("ilvl").val("val"))
		}
		r.styles[s.val("styleId")] = st
	}
}

func (r *reader) readNumbering(dir string) {
	r.numbering = map[string]map[int]bool{}
	e, _ := r.part(path.Join(dir, "numbering.xml"))
	abstract := map[string]map[int]bool{}
	for _, a := range e.all("abstractNum") {
		lv := map[int]bool{}
		for _, l := range a.Kids {
			if l.Name != "lvl" {
				continue
			}
			n, _ := strconv.Atoi(l.val("ilvl"))
			f := l.kid("numFmt").val("val")
			lv[n] = f != "" && f != "bullet" && f != "none"
		}
		abstract[a.val("abstractNumId")] = lv
	}
	for _, n := range e.all("num") {
		if lv, ok := abstract[n.kid("abstractNumId").val("val")]; ok {
			r.numbering[n.val("numId")] = lv
		}
	}
}

func (r *reader) readFootnotes(main string) {
	r.footnotes = map[string]string{}
	name := r.partByType(main, "footnotes")
	if name == "" {
		return
	}
	e, _ := r.part(name)
	for _, f := range e.all("footnote") {
		if t := f.val("type"); t == "separator" || t == "continuationSeparator" || t == "continuationNotice" {
			continue
		}
		r.footnotes[f.val("id")] = strings.TrimSpace(plainText(f))
	}
}

func (r *reader) readComments(main string) []Comment {
	name := r.partByType(main, "comments")
	if name == "" {
		return nil
	}
	e, _ := r.part(name)
	var out []Comment
	for _, c := range e.all("comment") {
		id := c.val("id")
		cm := Comment{ID: id, Author: c.val("author"), Date: c.val("date"), Text: strings.TrimSpace(plainText(c))}
		if q := r.quotes[id]; q != nil {
			cm.Quote = strings.TrimSpace(q.String())
		}
		out = append(out, cm)
	}
	return out
}

// title is the document's core title, when it has one.
func (r *reader) title() string {
	e, _ := r.part("docProps/core.xml")
	if t := e.all("title"); len(t) > 0 {
		return strings.TrimSpace(textOf(t[0]))
	}
	return ""
}

// textOf is an element's own character data and its descendants'.
func textOf(e *el) string {
	var b strings.Builder
	var walk func(*el)
	walk = func(x *el) {
		b.WriteString(x.Text)
		for _, k := range x.Kids {
			walk(k)
		}
	}
	walk(e)
	return b.String()
}

// plainText is the text of the paragraphs under e, one a line.
func plainText(e *el) string {
	var lines []string
	for _, p := range e.all("p") {
		var b strings.Builder
		var walk func(*el)
		walk = func(x *el) {
			switch x.Name {
			case "t":
				b.WriteString(x.Text)
			case "tab":
				b.WriteString("\t")
			case "br", "cr":
				b.WriteString("\n")
			case "del", "delText":
				return
			}
			for _, k := range x.Kids {
				walk(k)
			}
		}
		walk(p)
		lines = append(lines, b.String())
	}
	return strings.Join(lines, "\n")
}

// flat is a block read, before lists are nested.
type flat struct {
	node    prosemirror.Node
	list    string // "", "bullet", "ordered", "task"
	level   int
	quote   bool
	code    bool
	checked bool
}

// blocks reads a body's (or a cell's, a header's) block elements.
func (r *reader) blocks(part string, kids []*el) []prosemirror.Node {
	var items []flat
	var walk func([]*el)
	walk = func(kids []*el) {
		for _, k := range kids {
			switch k.Name {
			case "p":
				items = append(items, r.paragraph(part, k)...)
			case "tbl":
				items = append(items, flat{node: r.table(part, k)})
			case "sdt":
				walk(k.kid("sdtContent").Kids)
			case "customXml", "smartTag":
				walk(k.Kids)
			case "AlternateContent":
				if c := k.kid("Fallback"); c != nil {
					walk(c.Kids)
				}
			case "tcPr", "tblPr", "tblGrid", "trPr", "sectPr", "bookmarkStart", "bookmarkEnd", "proofErr", "permStart", "permEnd", "commentRangeStart", "commentRangeEnd":
				r.mark(k)
			default:
				r.warn("dropped unsupported content (%s)", k.Name)
			}
		}
	}
	walk(kids)
	return nest(items)
}

// mark follows comment ranges outside paragraphs.
func (r *reader) mark(k *el) {
	switch k.Name {
	case "commentRangeStart":
		id := k.val("id")
		r.open[id] = true
		if r.quotes[id] == nil {
			r.quotes[id] = &strings.Builder{}
		}
	case "commentRangeEnd":
		delete(r.open, k.val("id"))
	}
}

// nest groups list paragraphs into nested lists, quote paragraphs into
// block quotes and code paragraphs into code blocks.
func nest(items []flat) []prosemirror.Node {
	var out []prosemirror.Node
	for i := 0; i < len(items); {
		it := items[i]
		switch {
		case it.list != "":
			n, next := list(items, i, it.level)
			out = append(out, n)
			i = next
		case it.code:
			var lines []string
			for i < len(items) && items[i].code {
				lines = append(lines, inlineText(items[i].node))
				i++
			}
			cb := prosemirror.Node{Type: "codeBlock"}
			if t := strings.Join(lines, "\n"); t != "" {
				cb.Content = []prosemirror.Node{{Type: "text", Text: t}}
			}
			out = append(out, cb)
		case it.quote:
			q := prosemirror.Node{Type: "blockquote"}
			for i < len(items) && items[i].quote {
				q.Content = append(q.Content, items[i].node)
				i++
			}
			out = append(out, q)
		default:
			out = append(out, it.node)
			i++
		}
	}
	return out
}

// list is the list starting at items[i], at level, and the index after it.
func list(items []flat, i, level int) (prosemirror.Node, int) {
	kind := items[i].list
	types := map[string][2]string{"bullet": {"bulletList", "listItem"}, "ordered": {"orderedList", "listItem"}, "task": {"taskList", "taskItem"}}
	t := types[kind]
	l := prosemirror.Node{Type: t[0]}
	if kind == "ordered" {
		l.Attrs = map[string]any{"start": 1}
	}
	for i < len(items) && items[i].list != "" && items[i].level >= level {
		it := items[i]
		if it.level == level {
			if it.list != kind {
				break
			}
			li := prosemirror.Node{Type: t[1], Content: []prosemirror.Node{it.node}}
			if kind == "task" {
				li.Attrs = map[string]any{"checked": it.checked}
			}
			l.Content = append(l.Content, li)
			i++
			continue
		}
		// deeper: a sublist of the last item (or of an empty one)
		sub, next := list(items, i, it.level)
		if len(l.Content) == 0 {
			li := prosemirror.Node{Type: t[1], Content: []prosemirror.Node{{Type: "paragraph"}}}
			if kind == "task" {
				li.Attrs = map[string]any{"checked": false}
			}
			l.Content = append(l.Content, li)
		}
		last := &l.Content[len(l.Content)-1]
		last.Content = append(last.Content, sub)
		i = next
	}
	return l, i
}

func inlineText(n prosemirror.Node) string {
	var b strings.Builder
	for _, k := range n.Content {
		switch k.Type {
		case "text":
			b.WriteString(k.Text)
		case "hardBreak":
			b.WriteString("\n")
		}
	}
	return b.String()
}

// styleOf is a paragraph style's name and heading level, following
// basedOn for the level.
func (r *reader) styleOf(id string) (string, int) {
	st := r.styles[id]
	name := st.name
	if name == "" {
		name = strings.ToLower(id)
	}
	level := 0
	switch {
	case name == "title":
		level = 1
	case name == "subtitle":
		level = 2
	case strings.HasPrefix(name, "heading "):
		level, _ = strconv.Atoi(strings.TrimPrefix(name, "heading "))
	case strings.HasPrefix(strings.ToLower(id), "heading"):
		level, _ = strconv.Atoi(strings.TrimPrefix(strings.ToLower(id), "heading"))
	}
	seen := 0
	for level == 0 && id != "" && seen < 10 {
		if s := r.styles[id]; s.outline > 0 {
			level = s.outline
		}
		id = r.styles[id].based
		seen++
	}
	if level > 6 {
		level = 6
	}
	return name, level
}

// paragraph reads a w:p: one block, or more when it holds images or a page
// break (blocks of their own after it).
func (r *reader) paragraph(part string, p *el) []flat {
	ppr := p.kid("pPr")
	name, level := r.styleOf(ppr.kid("pStyle").val("val"))
	in := &inlines{r: r, part: part}
	in.walk(p.Kids, nil)
	content := in.nodes

	f := flat{}
	node := prosemirror.Node{Type: "paragraph", Content: content}
	if level > 0 {
		node.Type = "heading"
		node.Attrs = map[string]any{"level": level}
	}
	switch jc := ppr.kid("jc").val("val"); jc {
	case "center", "right":
		setAttr(&node, "textAlign", jc)
	case "both", "distribute":
		setAttr(&node, "textAlign", "justify")
	case "end":
		setAttr(&node, "textAlign", "right")
	}
	numID, lvl := r.numberingOf(ppr)
	if numID != "" && level == 0 {
		if levels, ok := r.numbering[numID]; ok && numID != "0" {
			f.list, f.level = "bullet", lvl
			if levels[lvl] {
				f.list = "ordered"
			}
		}
	}
	if f.list == "bullet" && len(node.Content) > 0 && node.Content[0].Type == "text" {
		t := node.Content[0].Text
		for _, box := range []struct {
			mark    string
			checked bool
		}{{"☐ ", false}, {"☑ ", true}, {"☒ ", true}} {
			if strings.HasPrefix(t, box.mark) {
				f.list, f.checked = "task", box.checked
				node.Content[0].Text = strings.TrimPrefix(t, box.mark)
				if node.Content[0].Text == "" {
					node.Content = node.Content[1:]
				}
				break
			}
		}
	}
	switch {
	case strings.Contains(name, "quote") || name == "block text":
		f.quote = true
	case name == "code" || name == "source code" || strings.Contains(name, "code block") || name == "html preformatted" || name == "plain text":
		f.code = true
	}
	if level == 0 && f.list == "" && !f.code && len(node.Content) == 0 && ppr.path("pBdr", "bottom") != nil {
		node = prosemirror.Node{Type: "horizontalRule"}
		f.quote = false
	}
	f.node = node
	out := []flat{f}
	for _, b := range in.after {
		out = append(out, flat{node: b})
	}
	if in.pageBreakBefore {
		out = append([]flat{{node: prosemirror.Node{Type: "pageBreak"}}}, out...)
	}
	// a paragraph that only held an image or a break is not kept empty
	if len(in.after) > 0 && len(content) == 0 && f.list == "" && level == 0 {
		out = out[1:]
	}
	return out
}

// numberingOf is a paragraph's list numbering and level: its own, else
// its style's (following basedOn).
func (r *reader) numberingOf(ppr *el) (string, int) {
	if np := ppr.kid("numPr"); np != nil && np.kid("numId") != nil {
		lvl, _ := strconv.Atoi(np.kid("ilvl").val("val"))
		return np.kid("numId").val("val"), lvl
	}
	id := ppr.kid("pStyle").val("val")
	for seen := 0; id != "" && seen < 10; seen++ {
		st := r.styles[id]
		if st.numID != "" {
			lvl := st.ilvl
			if np := ppr.kid("numPr"); np != nil && np.kid("ilvl") != nil {
				lvl, _ = strconv.Atoi(np.kid("ilvl").val("val"))
			}
			return st.numID, lvl
		}
		id = st.based
	}
	return "", 0
}

// setAttr sets one attribute of a node.
func setAttr(n *prosemirror.Node, k string, v any) {
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	n.Attrs[k] = v
}

// inlines collects a paragraph's inline nodes.
type inlines struct {
	r               *reader
	part            string
	nodes           []prosemirror.Node
	after           []prosemirror.Node // blocks that follow the paragraph: images, page breaks
	pageBreakBefore bool
}

func (in *inlines) text(s string, marks []prosemirror.Mark) {
	if s == "" {
		return
	}
	for id := range in.r.open {
		if q := in.r.quotes[id]; q != nil {
			q.WriteString(s)
		}
	}
	if n := len(in.nodes); n > 0 && in.nodes[n-1].Type == "text" && sameMarks(in.nodes[n-1].Marks, marks) {
		in.nodes[n-1].Text += s
		return
	}
	in.nodes = append(in.nodes, prosemirror.Node{Type: "text", Text: s, Marks: append([]prosemirror.Mark(nil), marks...)})
}

func sameMarks(a, b []prosemirror.Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, _ := json.Marshal(a[i])
		y, _ := json.Marshal(b[i])
		if !bytes.Equal(x, y) {
			return false
		}
	}
	return true
}

func withMark(marks []prosemirror.Mark, m prosemirror.Mark) []prosemirror.Mark {
	out := make([]prosemirror.Mark, 0, len(marks)+1)
	for _, x := range marks {
		if x.Type != m.Type {
			out = append(out, x)
		}
	}
	out = append(out, m)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

func (in *inlines) walk(kids []*el, marks []prosemirror.Mark) {
	for _, k := range kids {
		switch k.Name {
		case "r":
			in.run(k, marks)
		case "hyperlink":
			m := marks
			if rl, ok := in.r.relsOf(in.part)[k.val("id")]; ok && rl.external && safeHref(rl.target) {
				m = withMark(marks, prosemirror.Mark{Type: "link", Attrs: map[string]any{"href": rl.target}})
			}
			in.walk(k.Kids, m)
		case "ins", "moveTo":
			in.walk(k.Kids, withMark(marks, suggestion("insertion", k)))
		case "del", "moveFrom":
			in.walk(k.Kids, withMark(marks, suggestion("deletion", k)))
		case "smartTag", "customXml", "fldSimple", "dir", "bdo":
			in.walk(k.Kids, marks)
		case "sdt":
			in.walk(k.kid("sdtContent").Kids, marks)
		case "AlternateContent":
			if c := k.kid("Fallback"); c != nil {
				in.walk(c.Kids, marks)
			}
		case "commentRangeStart", "commentRangeEnd":
			in.r.mark(k)
		case "oMath", "oMathPara":
			in.r.warn("equations were kept as their text")
			in.text(textOf(k), marks)
		case "pPr", "bookmarkStart", "bookmarkEnd", "proofErr", "permStart", "permEnd", "rPr":
		default:
			in.r.warn("dropped unsupported content (%s)", k.Name)
		}
	}
}

func suggestion(kind string, k *el) prosemirror.Mark {
	author := k.val("author")
	return prosemirror.Mark{Type: kind, Attrs: map[string]any{"author": "docx:" + author, "name": author, "time": k.val("date"), "id": "docx-" + kind[:3] + "-" + k.val("id")}}
}

// safeHref keeps links a reader may follow: http, https and mailto.
func safeHref(h string) bool {
	l := strings.ToLower(strings.TrimSpace(h))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "mailto:")
}

var monospace = map[string]bool{"courier new": true, "courier": true, "consolas": true, "menlo": true, "monaco": true, "lucida console": true, "source code pro": true}

func (in *inlines) run(rn *el, marks []prosemirror.Mark) {
	rpr := rn.kid("rPr")
	if rpr.on("vanish") {
		return
	}
	m := marks
	if rpr.on("b") {
		m = withMark(m, prosemirror.Mark{Type: "bold"})
	}
	if rpr.on("i") {
		m = withMark(m, prosemirror.Mark{Type: "italic"})
	}
	if u := rpr.kid("u"); u != nil && u.val("val") != "none" && u.val("val") != "0" {
		m = withMark(m, prosemirror.Mark{Type: "underline"})
	}
	if rpr.on("strike") || rpr.on("dstrike") {
		m = withMark(m, prosemirror.Mark{Type: "strike"})
	}
	switch rpr.kid("vertAlign").val("val") {
	case "superscript":
		m = withMark(m, prosemirror.Mark{Type: "superscript"})
	case "subscript":
		m = withMark(m, prosemirror.Mark{Type: "subscript"})
	}
	if c := rpr.kid("color").val("val"); isHex(c) {
		m = withMark(m, prosemirror.Mark{Type: "textStyle", Attrs: map[string]any{"color": "#" + strings.ToLower(c)}})
	}
	if h := rpr.kid("highlight").val("val"); h != "" && h != "none" {
		m = withMark(m, prosemirror.Mark{Type: "highlight", Attrs: map[string]any{"color": highlightColor(h)}})
	} else if f := rpr.kid("shd").val("fill"); isHex(f) && !strings.EqualFold(f, "FFFFFF") {
		m = withMark(m, prosemirror.Mark{Type: "highlight", Attrs: map[string]any{"color": "#" + strings.ToLower(f)}})
	}
	cs := strings.ToLower(in.r.styles[rpr.kid("rStyle").val("val")].name)
	if monospace[strings.ToLower(rpr.kid("rFonts").val("ascii"))] || strings.Contains(cs, "verbatim") || strings.Contains(cs, "code") {
		m = withMark(m, prosemirror.Mark{Type: "code"})
	}
	for _, k := range rn.Kids {
		switch k.Name {
		case "t", "delText":
			in.text(k.Text, m)
		case "tab", "ptab":
			in.text("\t", m)
		case "noBreakHyphen":
			in.text("‑", m)
		case "softHyphen":
		case "br", "cr":
			if k.val("type") == "page" || k.val("type") == "column" {
				if len(in.nodes) == 0 {
					in.pageBreakBefore = true
				} else {
					in.after = append(in.after, prosemirror.Node{Type: "pageBreak"})
				}
				continue
			}
			in.nodes = append(in.nodes, prosemirror.Node{Type: "hardBreak"})
		case "footnoteReference", "endnoteReference":
			text := in.r.footnotes[k.val("id")]
			if k.Name == "endnoteReference" {
				in.r.warn("endnotes were dropped")
				continue
			}
			fn := prosemirror.Node{Type: "footnote"}
			if text != "" {
				fn.Content = []prosemirror.Node{{Type: "text", Text: strings.ReplaceAll(text, "\n", " ")}}
			}
			in.nodes = append(in.nodes, fn)
		case "drawing":
			if img, ok := in.r.image(in.part, k); ok {
				in.after = append(in.after, img)
			}
		case "pict", "object":
			in.r.warn("dropped an old-style picture or embedded object")
		case "AlternateContent":
			if c := k.kid("Choice"); c != nil && c.kid("drawing") != nil {
				if img, ok := in.r.image(in.part, c.kid("drawing")); ok {
					in.after = append(in.after, img)
				}
			} else if c := k.kid("Fallback"); c != nil {
				in.run(&el{Name: "r", Kids: append([]*el{rpr}, c.Kids...)}, marks)
			}
		case "sym":
			if ch, err := strconv.ParseUint(k.val("char"), 16, 32); err == nil && ch >= 0x20 {
				if ch >= 0xF000 {
					ch -= 0xF000
				}
				in.text(string(rune(ch)), m)
			}
		case "rPr", "lastRenderedPageBreak", "commentReference", "fldChar", "instrText", "annotationRef", "footnoteRef", "separator", "continuationSeparator":
		default:
			in.r.warn("dropped unsupported content (%s)", k.Name)
		}
	}
}

func isHex(s string) bool {
	if len(s) != 6 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

var highlights = map[string]string{"yellow": "#ffff00", "green": "#00ff00", "cyan": "#00ffff", "magenta": "#ff00ff", "blue": "#0000ff", "red": "#ff0000",
	"darkBlue": "#000080", "darkCyan": "#008080", "darkGreen": "#008000", "darkMagenta": "#800080", "darkRed": "#800000", "darkYellow": "#808000",
	"darkGray": "#808080", "lightGray": "#c0c0c0", "black": "#000000", "white": "#ffffff"}

func highlightColor(name string) string {
	if c, ok := highlights[name]; ok {
		return c
	}
	return "#ffff00"
}

var imageTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp", ".svg": "image/svg+xml"}

// image reads a drawing's picture as an image block with a data URL.
func (r *reader) image(part string, d *el) (prosemirror.Node, bool) {
	blips := d.all("blip")
	if len(blips) == 0 {
		r.warn("dropped a drawing that is not a picture")
		return prosemirror.Node{}, false
	}
	rl, ok := r.relsOf(part)[blips[0].val("embed")]
	if !ok || rl.external {
		r.warn("dropped a linked picture")
		return prosemirror.Node{}, false
	}
	ct := imageTypes[strings.ToLower(path.Ext(rl.target))]
	if ct == "" || ct == "image/svg+xml" {
		r.warn("dropped a picture of a kind a page cannot show (%s)", path.Ext(rl.target))
		return prosemirror.Node{}, false
	}
	f := r.files[rl.target]
	if f == nil {
		r.warn("dropped a missing picture")
		return prosemirror.Node{}, false
	}
	if f.UncompressedSize64 > MaxImageBytes || r.images+int(f.UncompressedSize64) > MaxImagesBytes {
		r.warn("dropped a picture too large to keep")
		return prosemirror.Node{}, false
	}
	b, err := r.read(rl.target)
	if err != nil || len(b) > MaxImageBytes {
		r.warn("dropped a picture too large to keep")
		return prosemirror.Node{}, false
	}
	r.images += len(b)
	attrs := map[string]any{"src": "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(b)}
	if pr := d.all("docPr"); len(pr) > 0 {
		if alt := pr[0].val("descr"); alt != "" {
			attrs["alt"] = alt
		} else if t := pr[0].val("title"); t != "" {
			attrs["alt"] = t
		}
	}
	return prosemirror.Node{Type: "image", Attrs: attrs}, true
}

// table reads a w:tbl, its merged cells as colspan and rowspan.
func (r *reader) table(part string, t *el) prosemirror.Node {
	type cellAt struct {
		row, idx int
	}
	var rows []prosemirror.Node
	below := map[int]cellAt{} // grid column → the cell a vertical merge continues
	for _, tr := range t.Kids {
		if tr.Name != "tr" {
			continue
		}
		header := tr.path("trPr", "tblHeader") != nil && tr.path("trPr", "tblHeader").val("val") != "0"
		row := prosemirror.Node{Type: "tableRow"}
		col := 0
		var cells []*el
		for _, k := range tr.Kids {
			switch k.Name {
			case "tc":
				cells = append(cells, k)
			case "sdt":
				for _, c := range k.kid("sdtContent").Kids {
					if c.Name == "tc" {
						cells = append(cells, c)
					}
				}
			}
		}
		for _, tc := range cells {
			span, _ := strconv.Atoi(tc.path("tcPr", "gridSpan").val("val"))
			if span < 1 {
				span = 1
			}
			vm := tc.path("tcPr", "vMerge")
			if vm != nil && vm.val("val") != "restart" {
				if at, ok := below[col]; ok {
					c := &rows[at.row].Content[at.idx]
					rs, _ := c.Attrs["rowspan"].(int)
					c.Attrs["rowspan"] = rs + 1
					col += span
					continue
				}
			}
			typ := "tableCell"
			if header {
				typ = "tableHeader"
			}
			content := r.blocks(part, tc.Kids)
			if len(content) == 0 {
				content = []prosemirror.Node{{Type: "paragraph"}}
			}
			cell := prosemirror.Node{Type: typ, Attrs: map[string]any{"colspan": span, "rowspan": 1}, Content: content}
			if vm != nil {
				below[col] = cellAt{row: len(rows), idx: len(row.Content)}
			} else {
				delete(below, col)
			}
			row.Content = append(row.Content, cell)
			col += span
		}
		if len(row.Content) > 0 {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return prosemirror.Node{Type: "paragraph"}
	}
	return prosemirror.Node{Type: "table", Content: rows}
}

// section reads the body's section: the page setup, and the headers and
// footers as the doc's attrs, as the rich-text editor keeps them.
func (r *reader) section(part string, s *el) map[string]any {
	if s == nil {
		return nil
	}
	attrs := map[string]any{}
	page := map[string]any{}
	if sz := s.kid("pgSz"); sz != nil {
		w, h := twips(sz.val("w")), twips(sz.val("h"))
		landscape := sz.val("orient") == "landscape" || w > h && h > 0
		if landscape {
			w, h = h, w
		}
		if w > 0 && h > 0 {
			page["width"], page["height"], page["landscape"] = w, h, landscape
			page["size"] = sizeOf(w, h)
		}
	}
	if m := s.kid("pgMar"); m != nil {
		page["margins"] = map[string]any{"top": twips(m.val("top")), "right": twips(m.val("right")), "bottom": twips(m.val("bottom")), "left": twips(m.val("left"))}
	}
	if s.on("titlePg") {
		page["differentFirst"] = true
	}
	if len(page) > 0 {
		attrs["page"] = page
	}
	for _, kind := range []string{"header", "footer"} {
		for _, ref := range s.Kids {
			if ref.Name != kind+"Reference" {
				continue
			}
			name := kind
			switch ref.val("type") {
			case "first":
				name = "first" + strings.ToUpper(kind[:1]) + kind[1:]
			case "even":
				r.warn("even pages' headers and footers were dropped")
				continue
			}
			rl, ok := r.relsOf(part)[ref.val("id")]
			if !ok || rl.external {
				continue
			}
			e, err := r.part(rl.target)
			if err != nil || e == nil || e.kid(kind[:3]) == nil && len(e.Kids) == 0 {
				continue
			}
			root := e.Kids[0]
			content := r.blocks(rl.target, root.Kids)
			if len(content) > 0 && !(len(content) == 1 && content[0].Type == "paragraph" && len(content[0].Content) == 0) {
				attrs[name] = prosemirror.Node{Type: "doc", Content: content}
			}
		}
	}
	return attrs
}

func twips(s string) float64 {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return float64(int(n/20*100+0.5)) / 100
}

func sizeOf(w, h float64) string {
	near := func(a, b float64) bool { return a-b < 2 && b-a < 2 }
	switch {
	case near(w, 612) && near(h, 792):
		return "letter"
	case near(w, 595.28) && near(h, 841.89):
		return "a4"
	case near(w, 612) && near(h, 1008):
		return "legal"
	}
	return "custom"
}
