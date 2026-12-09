package docs_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/docs"
	"github.com/SgtFlame/foundation/backend/features/docs/docstest"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

func local() features.ServiceArgs { return docstest.Local() }

func campaigns(t *testing.T) data.Deps { return docstest.Campaigns(t) }

// A bound table's written values are its rows as text (option names,
// related titles, money with its currency), at most its limit, saying
// when more match; a figure's are its aggregate, alone or by group.
func TestWrittenValues(t *testing.T) {
	d := campaigns(t)
	w, err := docs.Written(local(), d, prosemirror.BoundTable, docs.Binding{Entity: "campaign",
		Columns: []string{"title", "status", "budget", "owner"}, Sort: []data.Sort{{Field: "rank"}}, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Columns) != 4 || w.Columns[1].Name != "status" || len(w.Rows) != 3 || !w.More {
		t.Fatalf("written %+v", w)
	}
	if got := strings.Join(w.Rows[0].Cells, "|"); got != "Launch week|Live|1200.00 USD|Ana" {
		t.Errorf("first row %q", got)
	}
	md := prosemirror.Markdown(prosemirror.Node{Type: "doc", Content: []prosemirror.Node{docs.BoundNode(prosemirror.BoundTable, "Campaigns", docs.Binding{Entity: "campaign"}, w)}})
	if !strings.Contains(md, "**Campaigns**") || !strings.Contains(md, "| Webinar | Planned |") {
		t.Errorf("markdown %q", md)
	}
	// the default column is the title field, and a where narrows the rows
	w, err = docs.Written(local(), d, prosemirror.BoundTable, docs.Binding{Entity: "campaign", Where: map[string]json.RawMessage{"status": json.RawMessage(`"live"`)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Columns) != 1 || len(w.Rows) != 2 || w.More {
		t.Errorf("live campaigns %+v", w)
	}
	// figures
	w, err = docs.Written(local(), d, prosemirror.BoundFigure, docs.Binding{Entity: "campaign"})
	if err != nil || w.Value != "4" {
		t.Errorf("count %+v %v", w, err)
	}
	w, err = docs.Written(local(), d, prosemirror.BoundFigure, docs.Binding{Entity: "campaign", GroupBy: "status",
		Aggregates: []data.Aggregate{{Op: "sum", Field: "budget"}}})
	if err != nil || len(w.Groups) != 2 {
		t.Fatalf("by status %+v %v", w, err)
	}
	for _, g := range w.Groups {
		if g.Key == "Live" && !strings.HasPrefix(g.Value, "1250") || g.Key == "Planned" && !strings.HasPrefix(g.Value, "1100") {
			t.Errorf("group %+v", g)
		}
	}
}

// CheckBinding refuses what a block cannot show: an unknown type or
// field, a status that is not an enum, an unknown aggregate.
func TestCheckBinding(t *testing.T) {
	d := campaigns(t)
	for _, c := range []struct {
		typ  string
		b    docs.Binding
		want string
	}{
		{"paragraph", docs.Binding{Entity: "campaign"}, "bad_binding"},
		{prosemirror.BoundTable, docs.Binding{Entity: "nope"}, ""},
		{prosemirror.BoundTable, docs.Binding{Entity: "campaign", Columns: []string{"nope"}}, "field_not_found"},
		{prosemirror.BoundTable, docs.Binding{Entity: "campaign", Status: "title"}, "bad_binding"},
		{prosemirror.BoundFigure, docs.Binding{Entity: "campaign", Aggregates: []data.Aggregate{{Op: "median", Field: "budget"}}}, "bad_binding"},
	} {
		if _, _, err := docs.CheckBinding(local(), d, c.typ, c.b); err == nil {
			t.Errorf("%s %+v was accepted", c.typ, c.b)
		}
	}
	b, _, err := docs.CheckBinding(local(), d, prosemirror.BoundTable, docs.Binding{Entity: "campaign", Status: "status", Limit: 1000})
	if err != nil || b.Limit != docs.MaxBoundRows || len(b.Columns) != 1 {
		t.Errorf("defaults %+v %v", b, err)
	}
}

// WriteBound writes each top-level bound block's values into a document
// made from Markdown fences, and names a block whose binding fails.
func TestWriteBound(t *testing.T) {
	d := campaigns(t)
	md := "# Plan\n\n```boundFigure\n{\"title\": \"Campaigns\", \"binding\": {\"entity\": \"campaign\"}}\n```\n\n" +
		"```boundTable\n{\"title\": \"Live\", \"binding\": {\"entity\": \"campaign\", \"where\": {\"status\": \"live\"}}}\n```\n\n" +
		"```boundFigure\n{\"title\": \"Broken\", \"binding\": {\"entity\": \"nope\"}}\n```\n"
	var file prosemirror.File
	if err := json.Unmarshal(docs.MarkdownDocument(md), &file); err != nil {
		t.Fatal(err)
	}
	doc, problems := docs.WriteBound(local(), d, file.Doc)
	if len(problems) != 1 || !strings.Contains(problems[0], "nope") {
		t.Errorf("problems %v", problems)
	}
	var figure, table prosemirror.Node
	for _, n := range doc.Content {
		switch {
		case n.Type == prosemirror.BoundFigure && figure.Type == "":
			figure = n
		case n.Type == prosemirror.BoundTable:
			table = n
		}
	}
	if w := prosemirror.Written(figure); w.Value != "4" || w.At == "" {
		t.Errorf("the figure wrote %+v", w)
	}
	if w := prosemirror.Written(table); len(w.Rows) != 2 {
		t.Errorf("the table wrote %+v", w)
	}
}
