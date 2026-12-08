package prosemirror

import (
	"encoding/json"
	"strings"
	"testing"
)

func boundDoc(t *testing.T) Node {
	t.Helper()
	doc, err := Parse([]byte(`{"type":"doc","content":[
	 {"type":"paragraph","content":[{"type":"text","text":"Before"}]},
	 {"type":"boundTable","attrs":{"binding":{"entity":"gtmCampaign","columns":["name","status"]},
	  "written":{"columns":[{"id":"name","name":"Name"},{"id":"status","name":"Status"}],
	   "rows":[{"id":"c1","cells":["Launch | 2027","Planned"]},{"id":"c2","cells":["Webinar"]}],"more":true,"at":"2026-12-08T18:00:00Z"}},
	  "content":[{"type":"text","text":"Campaigns"}]},
	 {"type":"boundFigure","attrs":{"binding":{"entity":"crmDeal","aggregates":[{"op":"count"}]},"written":{"value":"12"}},
	  "content":[{"type":"text","text":"Active deals"}]},
	 {"type":"boundFigure","attrs":{"written":{"groups":[{"key":"Lead","value":"3"},{"key":"","value":"1"}]}},
	  "content":[{"type":"text","text":"Deals by stage"}]},
	 {"type":"boundTable","attrs":{"written":{"columns":[{"id":"name","name":"Name"}]}},"content":[{"type":"text","text":"Nothing yet"}]}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// A bound block's written values are what its derived Markdown, plain
// text and HTML hold (forge 62m-1a).
func TestBoundBlocks(t *testing.T) {
	doc := boundDoc(t)
	md := Markdown(doc)
	for _, want := range []string{
		"**Campaigns**\n\n| Name | Status |\n| --- | --- |\n| Launch \\| 2027 | Planned |\n| Webinar |  |\n\n*More rows match.*",
		"**Active deals**: 12",
		"**Deals by stage**\n\n|  | Value |\n| --- | --- |\n| Lead | 3 |\n| None | 1 |",
		"**Nothing yet**\n\n| Name |\n| --- |\n\n*No rows*",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("the Markdown lacks %q:\n%s", want, md)
		}
	}
	plain := PlainText(doc)
	for _, want := range []string{"Campaigns\nName\tStatus\nLaunch | 2027\tPlanned", "Active deals\n12", "Lead\t3"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the plain text lacks %q:\n%s", want, plain)
		}
	}
	h := HTML(doc)
	for _, want := range []string{`<figure class="boundTable"><figcaption>Campaigns</figcaption><table><thead><tr><th>Name</th>`, "<td>Launch | 2027</td>", `<figure class="boundFigure"><figcaption>Active deals</figcaption><p>12</p></figure>`} {
		if !strings.Contains(h, want) {
			t.Errorf("the HTML lacks %q:\n%s", want, h)
		}
	}
	// a citation's lines point into the block
	d := Derive(doc)
	if len(d.Blocks) < 3 {
		t.Fatalf("blocks %+v", d.Blocks)
	}
}

// A bound block suggested whole is removed whole when its suggestion is
// rejected, and its caption can be found to add blocks after it.
func TestBoundBlockSuggested(t *testing.T) {
	by := SuggestedBy{Author: "1", Name: "Ana", Time: 1, ID: "s1"}
	block := Node{Type: BoundTable, Attrs: map[string]any{"binding": map[string]any{"entity": "gtmCampaign"}},
		Content: []Node{{Type: "text", Text: "Campaigns", Marks: []Mark{{Type: MarkInsertion, Attrs: by.attrs(true)}}}}}
	doc := boundDoc(t)
	out, err := Suggest(doc, []SuggestEdit{{After: "Before", Blocks: []Node{block}}}, by)
	if err != nil {
		t.Fatal(err)
	}
	if out.Content[1].Type != BoundTable || len(out.Content) != len(doc.Content)+1 {
		raw, _ := json.Marshal(out)
		t.Fatalf("not added after Before: %s", raw)
	}
	if got := RejectSuggestions(out); len(got.Content) != len(doc.Content) {
		t.Errorf("rejecting left %d blocks, not %d", len(got.Content), len(doc.Content))
	}
	if _, err := Suggest(doc, []SuggestEdit{{After: "Active deals", Blocks: SuggestedBlocks("More", by)}}, by); err != nil {
		t.Errorf("a bound block's caption cannot be found: %v", err)
	}
}

// A writer that knows no bound blocks writes them as a bold caption and a
// table of what they last wrote (forge 62m-1b).
func TestBoundBlocksAsPlainBlocks(t *testing.T) {
	doc := boundDoc(t)
	table := BoundBlocks(doc.Content[1])
	if len(table) != 2 || table[0].Content[0].Text != "Campaigns" || table[1].Type != "table" || len(table[1].Content) != 3 {
		t.Fatalf("table %+v", table)
	}
	if fig := BoundBlocks(doc.Content[2]); len(fig) != 1 || fig[0].Content[0].Text != "Active deals: 12" {
		t.Errorf("figure %+v", fig)
	}
	if by := BoundBlocks(doc.Content[3]); len(by) != 2 || by[1].Content[2].Content[0].Content[0].Content[0].Text != "None" {
		t.Errorf("by group %+v", by)
	}
}
