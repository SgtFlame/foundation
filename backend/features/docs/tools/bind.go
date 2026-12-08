package docstools

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/SgtFlame/foundation/backend/features/docs"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// BindID is docs.bind's name (forge 62m-1a).
const BindID = "docs.bind"

// bindInput is docs.bind's input.
const bindInput = `{"type":"object","properties":{
 "page":{"type":"string","minLength":1,"description":"The page's id, as docs.read, docs.search or the workbench subject gives it"},
 "after":{"type":"string","description":"Text of the top-level block the bound block follows; empty adds it at the end"},
 "kind":{"type":"string","enum":["table","figure"],"description":"table: a live table of records; figure: one live number (a count, sum, average, min or max), alone or by group"},
 "caption":{"type":"string","minLength":1,"description":"The block's caption, shown above it, such as 'Live campaigns' or 'Budget by status'"},
 "binding":{"type":"object","description":"What the block shows, checked against the entity type (see entity.describe for field ids)","properties":{
  "entity":{"type":"string","minLength":1,"description":"The entity type's id"},
  "where":{"type":"object","description":"Field ids and the values records must have, such as {\"status\":\"live\"}"},
  "filter":{"type":"object","description":"A records filter: {field, op, value} or {and: [...]}/{or: [...]}"},
  "sort":{"type":"array","description":"A table's order","items":{"type":"object","properties":{"field":{"type":"string","description":"A field id"},"desc":{"type":"boolean","description":"Newest or largest first"}},"required":["field"]}},
  "columns":{"type":"array","items":{"type":"string"},"description":"A table's columns as field ids; the title field when left out"},
  "limit":{"type":"integer","minimum":1,"maximum":200,"description":"A table's most rows, 20 by default"},
  "status":{"type":"string","description":"An enum field a table shows as a status chip people may change"},
  "groupBy":{"type":"string","description":"A figure's grouping field id"},
  "aggregates":{"type":"array","description":"A figure's aggregate (the first is shown); a count when left out","items":{"type":"object","properties":{"op":{"type":"string","description":"count, sum, avg, min or max"},"field":{"type":"string","description":"The field it reads (not for count)"}},"required":["op"]}}},
  "required":["entity"]}},
 "required":["page","kind","caption","binding"]}`

// contributeBind registers docs.bind: a bound table or figure suggested
// into a page, its binding checked and run as the caller.
func contributeBind(reg *extensions.Registry, deps func() Deps) {
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: BindID, Order: 1225, Source: source},
		Title:       "Add a live table or figure to a Docs page",
		Description: "Suggests a bound block into a Docs page: a table of records or a figure (a count or sum, alone or by group) that stays current as the records change, shown to each reader as they may see the records. Use it for numbers and lists that live in records (campaigns, deals, tasks) rather than typing them, which would go stale. Nothing changes until someone accepts the suggestion. The caller must be able to read the records and to edit or comment on the page.",
		Input:       json.RawMessage(bindInput),
		Effect:      tools.EffectWrite,
		// A suggestion changes nothing until a person accepts it
		Asks: func(json.RawMessage) bool { return false },
		Run: func(call tools.Call) (tools.Result, error) {
			args, err := tools.Decode[struct {
				Page    string
				After   string
				Kind    string
				Caption string
				Binding docs.Binding
			}](call)
			if err != nil {
				return tools.Result{}, err
			}
			typ := map[string]string{"table": prosemirror.BoundTable, "figure": prosemirror.BoundFigure}[args.Kind]
			resp, w, err := Bind(call, deps(), args.Page, args.After, typ, args.Caption, args.Binding)
			if err != nil {
				return tools.Result{}, err
			}
			shown := w.Value
			if typ == prosemirror.BoundTable {
				shown = fmt.Sprintf("%d rows", len(w.Rows))
				if w.More {
					shown += " (more match)"
				}
			} else if len(w.Groups) > 0 {
				shown = fmt.Sprintf("%d groups", len(w.Groups))
			}
			return tools.Result{Content: map[string]any{"page": args.Page, "kind": args.Kind, "written": w, "live": resp.Live},
				Summary: fmt.Sprintf("Suggested a live %s, %q: %s", args.Kind, args.Caption, shown)}, nil
		},
	})
}

// Bind suggests a bound block of the type into the page as the call's
// suggestion: its binding is checked and run as the caller, and the block
// keeps the values it wrote (forge 62m-1a).
func Bind(call tools.Call, d Deps, page, after, typ, caption string, b docs.Binding) (collabservice.SuggestDocResponse, prosemirror.BoundWritten, error) {
	if d.Collab == nil {
		return collabservice.SuggestDocResponse{}, prosemirror.BoundWritten{}, errors.New("documents cannot be edited here")
	}
	if caption == "" {
		return collabservice.SuggestDocResponse{}, prosemirror.BoundWritten{}, errors.New("give the block a caption")
	}
	b, _, err := docs.CheckBinding(call.ServiceArgs, d.Records, typ, b)
	if err != nil {
		return collabservice.SuggestDocResponse{}, prosemirror.BoundWritten{}, err
	}
	w, err := docs.Written(call.ServiceArgs, d.Records, typ, b)
	if err != nil {
		return collabservice.SuggestDocResponse{}, w, err
	}
	block := prosemirror.SuggestedNode(docs.BoundNode(typ, caption, b, w), SuggestedBy(call, d).Edit(0))
	ref, _ := json.Marshal(map[string]string{"page": page})
	resp := d.Collab.SuggestDoc(collabservice.SuggestDocArgs{ServiceArgs: call.ServiceArgs, Kind: docs.DocumentKind, Ref: ref,
		Edits: []prosemirror.SuggestEdit{{After: after, Blocks: []prosemirror.Node{block}}}, By: SuggestedBy(call, d)})
	if resp.Common.Code >= 300 {
		return resp, w, errors.New(resp.Common.Message)
	}
	return resp, w, nil
}
