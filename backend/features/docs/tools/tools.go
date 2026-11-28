// Package docstools holds the docs library app's agent tools (forge
// 35a-3): docs.search, Volumes searched for pages only, as the run's
// retrieval options say and never as the model says, and docs.read, a page
// as its derived Markdown with its blocks. Making a page is the app's own
// createPage tool (docs.createPage), which also takes Markdown.
package docstools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/docs"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/retrieval/services/retrievalservice"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

const source = "docs"

// The tools' names.
const (
	SearchID = "docs.search"
	ReadID   = "docs.read"
)

// Deps are what the tools call, made after the registry.
type Deps struct {
	Root      string // the knowledge base root
	Retrieval retrievalservice.Service
	Records   data.Deps
}

// Contribute registers docs.search and docs.read.
func Contribute(reg *extensions.Registry, deps func() Deps) {
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: SearchID, Order: 1200, Source: source},
		Title:       "Search Docs pages",
		Description: "Searches Docs pages (the documents of the docs app's page trees) by meaning and keywords, in the Volumes this conversation or agent may search. Returns the best passages, each with its page id, Volume and lines and a [n] to cite it by; read a whole page with docs.read.",
		Input:       json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","minLength":1,"description":"What to look for, in words likely to appear in the pages"},"count":{"type":"integer","minimum":1,"maximum":20,"description":"How many passages, 6 by default"}},"required":["query"]}`),
		Effect:      tools.EffectRead,
		Run: func(call tools.Call) (tools.Result, error) {
			args, err := tools.Decode[struct {
				Query string
				Count int
			}](call)
			if err != nil {
				return tools.Result{}, err
			}
			d := deps()
			if d.Retrieval == nil {
				return tools.Result{}, errors.New("search is not available here")
			}
			resp := d.Retrieval.Retrieve(SearchArgs(call, args.Query, args.Count))
			if resp.Common.Code >= 300 {
				return tools.Result{}, errors.New(resp.Common.Message)
			}
			var found []retrieval.Scored
			var pages []map[string]any
			for _, s := range resp.Segments {
				page, ok := PageOf(s.Location.Path)
				if !ok {
					continue
				}
				found = append(found, s)
				pages = append(pages, map[string]any{"page": page, "volume": strconv.FormatUint(s.Location.VolumeID, 10), "title": s.Title, "startLine": s.Location.StartLine, "endLine": s.Location.EndLine})
			}
			content := map[string]any{"query": args.Query, "found": len(found), "pages": pages}
			return tools.Result{Content: content, Segments: found, Summary: fmt.Sprintf("Found %d passages in Docs pages", len(found))}, nil
		},
	})
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: ReadID, Order: 1210, Source: source},
		Title:       "Read a Docs page",
		Description: "Reads a Docs page by its id: its title and its document as Markdown, with each top-level block's id, type and lines (a citation's lines name blocks). The caller must be able to read the page: through its Volume, or a page role on it or an ancestor.",
		Input:       json.RawMessage(`{"type":"object","properties":{"page":{"type":"string","minLength":1,"description":"The page's id, as docs.search or the docs app's queries give it"}},"required":["page"]}`),
		Effect:      tools.EffectRead,
		Run: func(call tools.Call) (tools.Result, error) {
			args, err := tools.Decode[struct{ Page string }](call)
			if err != nil {
				return tools.Result{}, err
			}
			page, err := Read(call.ServiceArgs, deps(), args.Page)
			if err != nil {
				return tools.Result{}, err
			}
			return tools.Result{Content: page, Summary: fmt.Sprintf("Read *%s*", strings.NewReplacer("*", `\*`, "_", `\_`).Replace(fmt.Sprint(page["title"])))}, nil
		},
	})
}

// SearchArgs are docs.search's retrieval: the Volumes alone, narrowed by
// the run's options (forge 15a) and the workspace's scope (16c), never by
// the model's arguments.
func SearchArgs(call tools.Call, query string, count int) retrievalservice.RetrieveArgs {
	out := retrievalservice.RetrieveArgs{ServiceArgs: call.ServiceArgs, Query: query, TopK: count, Sources: []string{"library"}}
	if o, ok := retrieval.OptionsFrom(call.Context()); ok {
		out.LexicalSemantic, out.VolumeIDs = o.LexicalSemantic, o.VolumeIDs
		if len(o.Sources) > 0 && !slices.Contains(o.Sources, "library") {
			out.Sources = []string{"none"} // the run searches no Volumes
		}
		if o.TopK > 0 && count == 0 {
			out.TopK = o.TopK
		}
	}
	out.ExceptVolumeIDs = retrieval.ScopeFrom(call.Context()).ExceptVolumeIDs
	if out.TopK == 0 {
		out.TopK = 6
	}
	// Pages are a part of what a Volume holds: ask for more, keep the pages
	out.TopK = min(out.TopK*3, 50)
	return out
}

// PageOf is the page whose document a library path (relative to the
// knowledge base root) is.
func PageOf(p string) (string, bool) {
	dir, file := path.Split(p)
	if path.Base(strings.TrimSuffix(dir, "/")) != docs.PagesFolder {
		return "", false
	}
	return docs.PageIDOf(docs.PagesFolder + "/" + file)
}

// Read is a page for docs.read, as args' principal may read it.
func Read(args features.ServiceArgs, d Deps, id string) (map[string]any, error) {
	if d.Records.Projections == nil {
		return nil, errors.New("pages are not available here")
	}
	// The record is read as the docs service, then the caller's access to
	// the page decided as every docs query decides it
	svc := features.ServiceArgs{Ctx: args.Context(), Principal: features.ServicePrincipalFor(args.Principal.TenantID, "docs")}
	r, _, err := data.Get(svc, d.Records, docs.EntityPage, id)
	if err != nil || r == nil {
		return nil, fmt.Errorf("there is no page %q", id)
	}
	page := map[string]any{}
	for k, v := range r {
		var x any
		_ = json.Unmarshal(v, &x)
		page[k] = x
	}
	volume := fmt.Sprint(page["volume"])
	access := docs.PageAccess(args.Context(), args.Principal, volume, page)
	if access == "" {
		return nil, fmt.Errorf("there is no page %q", id) // never says a hidden page exists
	}
	if page["trashedAt"] != nil {
		return nil, fmt.Errorf("page %q is in the trash", id)
	}
	dir, err := docs.VolumeDir(d.Root, volume)
	if err != nil {
		return nil, fmt.Errorf("the page's Volume cannot be read")
	}
	raw, err := os.ReadFile(filepath.Join(dir, docs.PagesFolder, id+".doc.json"))
	if err != nil {
		return nil, fmt.Errorf("the page's document cannot be read")
	}
	doc, err := prosemirror.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("the page's document is not readable")
	}
	derived := prosemirror.Derive(doc)
	return map[string]any{"page": id, "title": page["title"], "volume": volume, "parent": page["parent"], "access": access,
		"markdown": derived.Markdown, "blocks": derived.Blocks}, nil
}
