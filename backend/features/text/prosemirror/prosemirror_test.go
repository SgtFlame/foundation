package prosemirror

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs:\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

func corpus(t *testing.T) Node {
	t.Helper()
	data, err := os.ReadFile("testdata/sop.doc.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestMarkdownGolden(t *testing.T) {
	golden(t, "sop.md", Markdown(corpus(t)))
}

func TestPlainTextGolden(t *testing.T) {
	golden(t, "sop.txt", PlainText(corpus(t)))
}

func TestBlocksPointIntoMarkdown(t *testing.T) {
	d := Derive(corpus(t))
	lines := strings.Split(d.Markdown, "\n")
	if len(d.Blocks) == 0 || d.Blocks[0].ID != "b1" || d.Blocks[1].ID != "b2" {
		t.Fatalf("blocks %+v", d.Blocks)
	}
	for _, b := range d.Blocks {
		if b.StartLine < 1 || b.EndLine < b.StartLine || b.EndLine > len(lines) {
			t.Fatalf("block %+v out of %d lines", b, len(lines))
		}
		if strings.TrimSpace(lines[b.StartLine-1]) == "" {
			t.Errorf("block %+v starts on a blank line", b)
		}
	}
	if b, ok := d.BlockAt(1); !ok || b.ID != "b1" {
		t.Errorf("line 1 is %+v %v", b, ok)
	}
	if _, ok := d.BlockAt(2); ok {
		t.Error("line 2 is the blank line between blocks")
	}
	// The table's lines all map to the table
	for _, b := range d.Blocks {
		if b.Type == "table" && b.EndLine-b.StartLine != 2 {
			t.Errorf("table spans %+v", b)
		}
	}
}

func TestParseAndEnvelope(t *testing.T) {
	bare := []byte(`{"type": "doc", "content": [{"type":"paragraph"}]}`)
	file, err := Envelope(bare)
	if err != nil || string(file) != `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph"}]}}` {
		t.Fatalf("envelope %s %v", file, err)
	}
	if again, _ := Envelope(file); string(again) != string(file) {
		t.Errorf("a file is not kept byte for byte: %s", again)
	}
	if _, err := Parse(Empty()); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{`[]`, `{}`, `{"format":2,"doc":{"type":"doc"}}`, `{"type":"paragraph"}`, `{"format":1,"doc":{"type":"x"}}`, `nope`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s parsed", bad)
		}
	}
}

func TestMarksAndEscaping(t *testing.T) {
	doc := Node{Type: "doc", Content: []Node{{Type: "paragraph", Content: []Node{
		{Type: "text", Text: " both ", Marks: []Mark{{Type: "bold"}, {Type: "italic"}}},
		{Type: "text", Text: "a_b"},
		{Type: "text", Text: "x`y", Marks: []Mark{{Type: "code"}}},
	}}}}
	if got := Markdown(doc); got != " _**both**_ a\\_b``x`y``\n" {
		t.Errorf("got %q", got)
	}
	if got := PlainText(doc); got != "both a_bx`y" {
		t.Errorf("plain %q", got)
	}
}

// Page view (forge 35b-2): the doc's page settings, headers and footers
// never reach the derived text; breaks are rules, and the table of
// contents and page numbers are derived where they are shown.
func TestPageViewNodes(t *testing.T) {
	doc, err := Parse([]byte(`{"format":1,"doc":{"type":"doc",
		"attrs":{"page":{"size":"a4","landscape":true},"header":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Secret header"},{"type":"pageNumber","attrs":{"kind":"page"}}]}]}},
		"content":[
		{"type":"tableOfContents"},
		{"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"One"}]},
		{"type":"paragraph","attrs":{"indentLeft":36,"indentFirst":18},"content":[{"type":"text","text":"Page "},{"type":"pageNumber","attrs":{"kind":"page"}}]},
		{"type":"pageBreak"},
		{"type":"sectionBreak"},
		{"type":"paragraph","content":[{"type":"text","text":"End"}]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := Markdown(doc), "# One\n\nPage \n\n---\n\n---\n\nEnd\n"; got != want {
		t.Errorf("markdown %q, want %q", got, want)
	}
	if got := PlainText(doc); strings.Contains(got, "Secret") || !strings.Contains(got, "End") {
		t.Errorf("plain text %q", got)
	}
}

// Block mode's blocks (forge 35c-2) have Markdown of their own.
func TestBlockModeNodes(t *testing.T) {
	doc, err := Parse([]byte(`{"type":"doc","content":[
		{"type":"toggle","attrs":{"open":false},"content":[{"type":"toggleTitle","content":[{"type":"text","text":"More"}]},{"type":"paragraph","content":[{"type":"text","text":"Hidden"}]}]},
		{"type":"toggle","attrs":{"level":2},"content":[{"type":"toggleTitle","content":[{"type":"text","text":"Steps"}]},{"type":"paragraph","content":[{"type":"text","text":"One"}]}]},
		{"type":"callout","attrs":{"icon":"💡"},"content":[{"type":"paragraph","content":[{"type":"text","text":"Note"}]}]},
		{"type":"columns","content":[{"type":"column","content":[{"type":"paragraph","content":[{"type":"text","text":"Left"}]}]},{"type":"column","content":[{"type":"paragraph","content":[{"type":"text","text":"Right"}]}]}]},
		{"type":"pageLink","attrs":{"page":"123","title":"Week [1]"}},
		{"type":"fileBlock","attrs":{"name":"plan.pdf","url":"/api/v1/records/files/x"}},
		{"type":"embed","attrs":{"href":"workbench:task/9","title":"Task 9"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := "<details>\n<summary>More</summary>\n\nHidden\n\n</details>\n\n## Steps\n\nOne\n\n> 💡 Note\n\nLeft\n\nRight\n\n" +
		"[Week \\[1\\]](workbench:docsPage/123)\n\n[plan.pdf](/api/v1/records/files/x)\n\n[Task 9](workbench:task/9)\n"
	if got := Markdown(doc); got != want {
		t.Errorf("markdown %q, want %q", got, want)
	}
	if got := PlainText(doc); !strings.Contains(got, "Hidden") || !strings.Contains(got, "Week [1]") || !strings.Contains(got, "Task 9") {
		t.Errorf("plain text %q", got)
	}
}

// Chips (forge 35b-4): a record's is a workbench link with its title, a
// person's @name, a date its text, in the Markdown and the plain text.
func TestChips(t *testing.T) {
	doc, err := Parse([]byte(`{"type":"doc","content":[{"type":"paragraph","content":[
	 {"type":"text","text":"Ask "},{"type":"chip","attrs":{"kind":"user","id":"7","label":"Ana"}},
	 {"type":"text","text":" about "},{"type":"chip","attrs":{"kind":"record","entity":"crmContact","id":"42","label":"Acme [EU]"}},
	 {"type":"text","text":" by "},{"type":"chip","attrs":{"kind":"date","date":"2026-12-01","label":"Dec 1, 2026"}},
	 {"type":"text","text":", see "},{"type":"chip","attrs":{"kind":"record","entity":"docsPage","id":"9"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := Markdown(doc), "Ask @Ana about [Acme \\[EU\\]](workbench:crmContact/42) by Dec 1, 2026, see [Untitled](workbench:docsPage/9)\n"; got != want {
		t.Errorf("Markdown = %q, want %q", got, want)
	}
	if got, want := PlainText(doc), "Ask @Ana about Acme [EU] by Dec 1, 2026, see 9"; !strings.HasPrefix(got, want) {
		t.Errorf("PlainText = %q, want %q", got, want)
	}
}

// A poem (forge 35f-5) keeps its lines and stanzas in Markdown, and the
// prosody scan reads them back.
func TestPoem(t *testing.T) {
	doc, err := Parse([]byte(`{"type":"doc","content":[{"type":"poem","content":[
		{"type":"paragraph","content":[{"type":"text","text":"one line"},{"type":"hardBreak"},{"type":"text","text":"  two line"}]},
		{"type":"paragraph","content":[{"type":"text","text":"three"}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := Markdown(doc), "one line\\\n  two line\n\nthree\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
