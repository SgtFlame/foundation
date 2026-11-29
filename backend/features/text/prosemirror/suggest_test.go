package prosemirror

import (
	"encoding/json"
	"strings"
	"testing"
)

var by = SuggestedBy{Author: "agent:7", Name: "Editor", Time: 1000, ID: "s1"}

func mustParse(t *testing.T, s string) Node {
	t.Helper()
	doc, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func asFile(t *testing.T, doc Node) []byte {
	t.Helper()
	b, err := json.Marshal(File{Format: Format, Doc: doc})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A suggested replacement leaves the derived text alone until accepted,
// keeps the found text's marks, and is only suggestions (forge 35b-5).
func TestSuggestReplace(t *testing.T) {
	plain := `{"format":1,"doc":{"type":"doc","content":[
	 {"type":"paragraph","content":[{"type":"text","text":"The "},{"type":"text","text":"quick brown","marks":[{"type":"bold"}]},{"type":"text","text":" fox."}]},
	 {"type":"paragraph","content":[{"type":"text","text":"It jumps."}]}]}}`
	doc := mustParse(t, plain)
	got, err := Suggest(doc, []SuggestEdit{{Find: "brown fox", Replace: "red fox"}}, by)
	if err != nil {
		t.Fatal(err)
	}
	if md := Markdown(got); md != Markdown(doc) {
		t.Errorf("derived markdown changed: %q", md)
	}
	if err := SuggestionsOnly([]byte(plain), asFile(t, got)); err != nil {
		t.Errorf("not only suggestions: %v", err)
	}
	p := got.Content[0].Content
	var texts []string
	for _, n := range p {
		var marks []string
		for _, m := range n.Marks {
			marks = append(marks, m.Type)
		}
		texts = append(texts, n.Text+"["+strings.Join(marks, ",")+"]")
	}
	want := "The [] | quick [bold] | brown[bold,deletion] |  fox[deletion] | red fox[bold,insertion] | .[]"
	if strings.Join(texts, " | ") != want {
		t.Errorf("got %s\nwant %s", strings.Join(texts, " | "), want)
	}
	ins := p[4].Marks[1]
	if ins.Attrs["author"] != "agent:7" || ins.Attrs["id"] != "s1.1" {
		t.Errorf("insertion attrs %v", ins.Attrs)
	}
}

// A Find must be in one block, once, never inside suggested text.
func TestSuggestFindRules(t *testing.T) {
	doc := mustParse(t, `{"type":"doc","content":[
	 {"type":"paragraph","content":[{"type":"text","text":"one two"},{"type":"hardBreak"},{"type":"text","text":"three"}]},
	 {"type":"paragraph","content":[{"type":"text","text":"two"},{"type":"text","text":" four","marks":[{"type":"insertion","attrs":{"id":"x"}}]}]}]}`)
	for _, c := range []struct{ find, err string }{
		{"two", "occurs 2 times"},
		{"four", "not in the document"},
		{"two three", "not in the document"},
		{"", "no text"},
	} {
		if _, err := Suggest(doc, []SuggestEdit{{Find: c.find, Replace: "x"}}, by); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("find %q: %v, want %q", c.find, err, c.err)
		}
	}
	if _, err := Suggest(doc, []SuggestEdit{{Find: "one two", Replace: "1 2"}}, by); err != nil {
		t.Error(err)
	}
}

// Blocks suggested whole go whole when rejected, a table among them.
func TestSuggestBlocks(t *testing.T) {
	plain := `{"format":1,"doc":{"type":"doc","content":[
	 {"type":"paragraph","content":[{"type":"text","text":"Sales by region:"}]},
	 {"type":"paragraph","content":[{"type":"text","text":"The end."}]}]}}`
	doc := mustParse(t, plain)
	blocks := SuggestedBlocks("| Region | Sales |\n| --- | --- |\n| North | 10 |\n| South |  |\n\n---", by)
	if len(blocks) != 1 || blocks[0].Type != "table" {
		t.Fatalf("blocks %+v", blocks)
	}
	if rows := blocks[0].Content; len(rows) != 3 || rows[0].Content[0].Type != "tableHeader" || rows[2].Content[1].Type != "tableCell" {
		t.Fatalf("rows %+v", rows)
	}
	got, err := Suggest(doc, []SuggestEdit{{After: "Sales by region", Blocks: blocks}}, by)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 3 || got.Content[1].Type != "table" {
		t.Fatalf("content %+v", got.Content)
	}
	if md := Markdown(got); md != Markdown(doc) {
		t.Errorf("derived markdown changed: %q", md)
	}
	if err := SuggestionsOnly([]byte(plain), asFile(t, got)); err != nil {
		t.Errorf("not only suggestions: %v", err)
	}
	// Typing a suggestion into an empty paragraph keeps it when rejected
	empty := mustParse(t, `{"type":"doc","content":[{"type":"paragraph"},{"type":"paragraph","content":[{"type":"text","text":"hi","marks":[{"type":"insertion","attrs":{"id":"t"}}]}]}]}`)
	if n := len(RejectSuggestions(empty).Content); n != 2 {
		t.Errorf("%d blocks after rejecting typed text", n)
	}
	// All or none
	if _, err := Suggest(doc, []SuggestEdit{{Find: "The end", Replace: "Fin"}, {After: "missing", Blocks: blocks}}, by); err == nil || !strings.HasPrefix(err.Error(), "edit 2:") {
		t.Errorf("err %v", err)
	}
}
