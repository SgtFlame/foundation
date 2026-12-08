package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

func markdownOf(t *testing.T, file []byte) string {
	t.Helper()
	doc, err := prosemirror.Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	return prosemirror.Markdown(doc)
}

func TestDump(t *testing.T) {
	if os.Getenv("DOCX_DUMP") == "" {
		t.Skip()
	}
	files, _ := filepath.Glob("testdata/docx/*.docx")
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		res, err := Read(raw)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		t.Logf("== %s (%s)\n%s\ncomments %+v\nwarnings %v\n%s", f, res.Title, markdownOf(t, res.File), res.Comments, res.Warnings, strings.ReplaceAll(string(res.File), `"type"`, "\n\"type\"")[:min(3000, len(res.File))])
	}
}

func corpus(t *testing.T) map[string][]byte {
	t.Helper()
	files, _ := filepath.Glob("testdata/docx/*.docx")
	if len(files) < 4 {
		t.Fatalf("the corpus has %d files", len(files))
	}
	out := map[string][]byte{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(f)] = raw
	}
	return out
}

// Every corpus file reads, writes and reads again to the same document
// and comments (35d-1's round trip).
func TestCorpusRoundTrip(t *testing.T) {
	for name, raw := range corpus(t) {
		t.Run(name, func(t *testing.T) {
			first, err := Read(raw)
			if err != nil {
				t.Fatal(err)
			}
			written, err := Write(first.File, Options{Title: first.Title, Comments: first.Comments})
			if err != nil {
				t.Fatal(err)
			}
			again, err := Read(written.Bytes)
			if err != nil {
				t.Fatal(err)
			}
			if a, b := canonical(t, first.File), canonical(t, again.File); a != b {
				t.Fatalf("the round trip changed the document:\nbefore %s\nafter  %s", a, b)
			}
			if len(first.Comments) != len(again.Comments) {
				t.Fatalf("comments %v became %v", first.Comments, again.Comments)
			}
			for i := range first.Comments {
				a, b := first.Comments[i], again.Comments[i]
				if a.Author != b.Author || a.Text != b.Text || a.Quote != b.Quote {
					t.Fatalf("comment %+v became %+v", a, b)
				}
			}
			if first.Title != again.Title {
				t.Fatalf("title %q became %q", first.Title, again.Title)
			}
			if len(again.Warnings) > 0 {
				t.Fatalf("reading what was written warned: %v", again.Warnings)
			}
		})
	}
}

// canonical is a document file as JSON with its suggestion marks' ids
// left out (a writer numbers them anew).
func canonical(t *testing.T, file []byte) string {
	t.Helper()
	doc, err := prosemirror.Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	var strip func(n *prosemirror.Node)
	strip = func(n *prosemirror.Node) {
		for i := range n.Marks {
			if n.Marks[i].Type == "insertion" || n.Marks[i].Type == "deletion" {
				delete(n.Marks[i].Attrs, "id")
			}
		}
		for i := range n.Content {
			strip(&n.Content[i])
		}
	}
	strip(&doc)
	// a default page setup is what a file without one is shown with
	if p, ok := doc.Attrs["page"].(map[string]any); ok && p["size"] == "letter" && p["landscape"] == false && len(p) == 5 {
		if m, _ := jsonMarshal(p["margins"]); string(m) == `{"bottom":72,"left":72,"right":72,"top":72}` {
			delete(doc.Attrs, "page")
			if len(doc.Attrs) == 0 {
				doc.Attrs = nil
			}
		}
	}
	b, _ := jsonMarshal(doc)
	return string(b)
}

func find(n prosemirror.Node, typ string) []prosemirror.Node {
	var out []prosemirror.Node
	if n.Type == typ {
		out = append(out, n)
	}
	for _, k := range n.Content {
		out = append(out, find(k, typ)...)
	}
	return out
}

func hasMark(n prosemirror.Node, text, mark string) bool {
	for _, t := range find(n, "text") {
		if t.Text == text {
			for _, m := range t.Marks {
				if m.Type == mark {
					return true
				}
			}
		}
	}
	return false
}

// What python-docx and the tracked copy hold reads as the editor keeps it.
func TestReadDetails(t *testing.T) {
	c := corpus(t)
	res, err := Read(c["pythondocx.docx"])
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := prosemirror.Parse(res.File)
	page, _ := doc.Attrs["page"].(map[string]any)
	if page["size"] != "a4" || page["landscape"] != true {
		t.Errorf("page setup: %v", page)
	}
	if doc.Attrs["header"] == nil || doc.Attrs["footer"] == nil {
		t.Errorf("no header or footer: %v", doc.Attrs)
	}
	if !hasMark(doc, "ten percent", "bold") || !hasMark(doc, "ten percent", "textStyle") || !hasMark(doc, "churn", "highlight") || !hasMark(doc, "2", "subscript") {
		t.Errorf("marks: %s", res.File)
	}
	var centered bool
	for _, p := range find(doc, "paragraph") {
		if len(p.Content) > 0 && p.Content[0].Text == "Centered note" {
			centered = p.Attrs["textAlign"] == "center"
		}
	}
	if !centered {
		t.Error("the centered paragraph lost its alignment")
	}
	cells := find(doc, "tableCell")
	spans := map[string]string{}
	for _, cell := range cells {
		spans[inlineText(cell.Content[0])] = jsonString(cell.Attrs)
	}
	if spans["wide"] != `{"colspan":2,"rowspan":1}` || spans["tall"] != `{"colspan":1,"rowspan":2}` || len(cells) != 7 {
		t.Errorf("merged cells: %v", spans)
	}
	if len(find(doc, "image")) != 1 || len(find(doc, "bulletList")) != 1 || len(find(doc, "orderedList")) != 1 {
		t.Errorf("images or lists: %s", res.File)
	}

	tr, err := Read(c["tracked.docx"])
	if err != nil {
		t.Fatal(err)
	}
	tdoc, _ := prosemirror.Parse(tr.File)
	if !hasMark(tdoc, " added", "insertion") || !hasMark(tdoc, " removed", "deletion") || !strings.Contains(string(tr.File), `"name":"Dana"`) {
		t.Errorf("tracked changes: %s", tr.File)
	}
}

func jsonString(v any) string {
	b, _ := jsonMarshal(v)
	return string(b)
}

// Write places a comment on the words it quotes, mid-paragraph, and keeps
// task lists, nested lists and footnotes.
func TestWriteDetails(t *testing.T) {
	file := []byte(`{"format":1,"doc":{"type":"doc","content":[
		{"type":"paragraph","content":[{"type":"text","text":"Budget is "},{"type":"text","text":"tight","marks":[{"type":"bold"}]},{"type":"text","text":" this quarter."},{"type":"footnote","content":[{"type":"text","text":"Per finance."}]}]},
		{"type":"taskList","content":[{"type":"taskItem","attrs":{"checked":true},"content":[{"type":"paragraph","content":[{"type":"text","text":"Done thing"}]},
			{"type":"orderedList","attrs":{"start":1},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"sub step"}]}]}]}]}]},
		{"type":"paragraph","content":[{"type":"text","text":"Café ☕ <tags> & such"}]}]}}`)
	w, err := Write(file, Options{Comments: []Comment{{Author: "Carol", Text: "How tight?", Quote: "is tight this"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Warnings) > 0 {
		t.Errorf("warnings: %v", w.Warnings)
	}
	back, err := Read(w.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Comments) != 1 || back.Comments[0].Quote != "is tight this" {
		t.Fatalf("comments: %+v", back.Comments)
	}
	md := markdownOf(t, back.File)
	for _, want := range []string{"Budget is **tight** this quarter.[^1]", "- [x] Done thing", "1. sub step", "Café ☕ <tags> & such", "[^1]: Per finance."} {
		if !strings.Contains(md, want) {
			t.Errorf("no %q in\n%s", want, md)
		}
	}
}

// A file that is not a Word document, one too large and a zip bomb are
// refused without reading them through.
func TestReadRefuses(t *testing.T) {
	if _, err := Read([]byte("not a zip")); !errors.Is(err, ErrNotDocx) {
		t.Errorf("not a zip: %v", err)
	}
	if _, err := Read(make([]byte, MaxBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, _ := z.Create("word/document.xml")
	_, _ = f.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>`))
	chunk := bytes.Repeat([]byte("a"), 1<<20)
	for i := 0; i < MaxUnzipped>>20+2; i++ {
		_, _ = f.Write(chunk)
	}
	_ = z.Close()
	if _, err := Read(buf.Bytes()); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a zip bomb: %v", err)
	}
	buf.Reset()
	z = zip.NewWriter(&buf)
	f, _ = z.Create("word/document.xml")
	_, _ = f.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + strings.Repeat("<w:p/>", maxElements+10) + `</w:body></w:document>`))
	_ = z.Close()
	if _, err := Read(buf.Bytes()); err == nil {
		t.Error("too many elements were read")
	}
}

// A bound table goes into Word as its caption and the rows it last wrote
// (forge 62m-1b).
func TestWriteBoundBlock(t *testing.T) {
	file := []byte(`{"format":1,"doc":{"type":"doc","content":[
		{"type":"boundTable","attrs":{"written":{"columns":[{"id":"t","name":"Title"}],"rows":[{"id":"1","cells":["Launch week"]}]}},"content":[{"type":"text","text":"Campaigns"}]}]}}`)
	w, err := Write(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	back, err := Read(w.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	md := markdownOf(t, back.File)
	for _, want := range []string{"**Campaigns**", "Launch week"} {
		if !strings.Contains(md, want) {
			t.Errorf("no %q in\n%s", want, md)
		}
	}
}
