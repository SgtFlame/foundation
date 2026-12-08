package docs

import (
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

// A boundTable or boundFigure fence in Markdown becomes a bound block
// (forge 62m-2c); another fence, or one that is not a binding, stays code.
func TestBoundFences(t *testing.T) {
	md := "# Plan\n\n```boundTable\n{\"title\": \"Launch order\", \"binding\": {\"entity\": \"gtmCampaign\", \"where\": {\"plan\": \"p1\"}, \"columns\": [\"name\", \"status\"], \"status\": \"status\"}}\n```\n\n" +
		"```boundFigure\n{\"binding\": {\"entity\": \"gtmDecision\"}}\n```\n\n```boundTable\nnot json\n```\n\n```go\nfmt.Println(1)\n```\n"
	var f prosemirror.File
	if err := json.Unmarshal(MarkdownDocument(md), &f); err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, n := range f.Doc.Content {
		types = append(types, n.Type)
	}
	want := []string{"heading", prosemirror.BoundTable, prosemirror.BoundFigure, "codeBlock", "codeBlock"}
	if len(types) != len(want) {
		t.Fatalf("blocks %v, want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Fatalf("blocks %v, want %v", types, want)
		}
	}
	table := f.Doc.Content[1]
	b, _ := table.Attrs["binding"].(map[string]any)
	if b["entity"] != "gtmCampaign" || b["status"] != "status" || prosemirror.PlainText(prosemirror.Node{Type: "doc", Content: []prosemirror.Node{{Type: "paragraph", Content: table.Content}}}) == "" {
		t.Fatalf("table %+v", table)
	}
	if table.Content[0].Text != "Launch order" || len(f.Doc.Content[2].Content) != 0 {
		t.Fatalf("captions %+v %+v", table.Content, f.Doc.Content[2].Content)
	}
}
