package docstools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/docs/docstest"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// room is a collab service that applies suggestions to one document.
type room struct {
	collabservice.Service
	doc prosemirror.Node
	got collabservice.SuggestDocArgs
}

func (r *room) SuggestDoc(args collabservice.SuggestDocArgs) collabservice.SuggestDocResponse {
	r.got = args
	doc, err := prosemirror.Suggest(r.doc, args.Edits, args.By)
	if err != nil {
		return collabservice.SuggestDocResponse{Common: features.ServiceResponse{Code: 409, Message: err.Error()}}
	}
	r.doc = doc
	return collabservice.SuggestDocResponse{Common: features.OK(), Live: true}
}

// docs.bind suggests a bound table after the block it names, its caption
// marked as a block insertion and its written rows the records' as the
// caller reads them; a binding the type refuses suggests nothing.
func TestBindSuggestsABoundBlock(t *testing.T) {
	records := docstest.Campaigns(t)
	r := &room{doc: prosemirror.FromMarkdown("# Plan\n\nOur campaigns:\n\nThe end.")}
	reg := extensions.NewRegistry()
	Contribute(reg, func() Deps { return Deps{Records: records, Collab: r} })
	var bind tools.Tool
	for _, tl := range tools.Tools.All(reg) {
		if tl.ID == BindID {
			bind = tl
		}
	}
	run := func(args map[string]any) (tools.Result, error) {
		raw, _ := json.Marshal(args)
		return bind.Run(tools.Call{ServiceArgs: docstest.Local(), Name: BindID, Args: raw})
	}
	res, err := run(map[string]any{"page": "p1", "after": "Our campaigns:", "kind": "table", "caption": "Live campaigns",
		"binding": map[string]any{"entity": "campaign", "where": map[string]any{"status": "live"}, "columns": []string{"title", "budget"}, "status": "status"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Summary, "2 rows") || string(r.got.Ref) != `{"page":"p1"}` {
		t.Errorf("summary %q ref %s", res.Summary, r.got.Ref)
	}
	if len(r.doc.Content) != 4 || r.doc.Content[2].Type != prosemirror.BoundTable {
		t.Fatalf("doc %+v", r.doc.Content)
	}
	b := r.doc.Content[2]
	if m := b.Content[0].Marks; len(m) != 1 || m[0].Type != prosemirror.MarkInsertion || m[0].Attrs["block"] != true {
		t.Errorf("caption marks %+v", m)
	}
	if binding, _ := b.Attrs["binding"].(map[string]any); binding["limit"] != float64(docs20) {
		t.Errorf("binding %+v", binding)
	}
	// the page's text reads with suggestions rejected until it is accepted
	if md := prosemirror.Markdown(r.doc); strings.Contains(md, "Live campaigns") {
		t.Errorf("markdown %q", md)
	}
	written, _ := b.Attrs["written"].(map[string]any)
	if rows, _ := written["rows"].([]any); len(rows) != 2 {
		t.Errorf("written %+v", written)
	}
	// refused: nothing suggested
	r.got = collabservice.SuggestDocArgs{}
	if _, err := run(map[string]any{"page": "p1", "kind": "figure", "caption": "Spend", "binding": map[string]any{"entity": "campaign", "aggregates": []any{map[string]any{"op": "sum", "field": "nope"}}}}); err == nil || r.got.Ref != nil {
		t.Errorf("a bad binding: %v, sent %s", err, r.got.Ref)
	}
}

const docs20 = 20
