// Package docsnodes holds the nodes the docs library app's graphs use to
// reach a Volume (forge 35a-2): Create page file, Remove page file and May
// use Volume. Writing files is a side effect, so the first two run in
// function, action, agent and trigger graphs, never in a command's
// decision; May use Volume is pure, for commands and queries to keep to a
// Volume's grants.
package docsnodes

import (
	"encoding/json"
	"fmt"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/docs"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
)

const source = "docs"

// The nodes' ids.
const (
	CreatePageFileID = "docs.createPageFile"
	RemovePageFileID = "docs.removePageFile"
	MayUseVolumeID   = "docs.mayUseVolume"
	VisiblePagesID   = "docs.visiblePages"
	TemplatesID      = "docs.templates"
)

var effectKinds = []string{cognition.KindFunction, cognition.KindAgent, livenodes.KindAction, livenodes.KindTrigger}

var filePin = func(id, name, description string, optional bool) cognition.Pin {
	return cognition.Pin{ID: id, Name: name, Type: "json", Optional: optional, Description: description}
}

// Contribute registers the nodes; deps returns the Volumes once made.
func Contribute(reg *extensions.Registry, deps func() docs.Deps) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: CreatePageFileID, Source: source, Order: 1200}, Title: "Create page file", Category: "Docs",
		Description: "Makes a page's document file, pages/<page>.doc.json in a Volume, as the run's principal (who needs volume.write on it): empty, or a copy of a template page's document. Run it before the page's record is made, so a page never names a file that does not exist (forge 35a-2).",
		Example:     "Create page file in the args' volume for a New id, copying the template's file, then send docs.page.add",
		Tags:        []string{"docs", "page", "volume", "file", "document"},
		Kinds:       effectKinds, Effects: true, External: true,
		Sample: cognition.Values{"file": map[string]any{"volumeId": "7340032000", "path": "pages/7340032001.doc.json"}},
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, ""),
				cognition.DataPin("volume", "Volume", "string", "The Volume's id"),
				cognition.DataPin("page", "Page", "string", "The new page's id"),
				filePin("from", "From", "A template page's file {volumeId, path} to copy, read as the run's principal", true),
				{ID: "template", Name: "Built-in template", Type: "string", Optional: true, Description: "A built-in template's id (builtin:sop, builtin:meeting-notes, builtin:project-brief, builtin:policy) when from is unconnected"},
				{ID: "markdown", Name: "Markdown", Type: "string", Optional: true, Description: "Markdown read into the document when neither from nor template gives one; an empty document when nothing does"},
				filePin("parent", "Parent", "The parent page's record: who holds Member on it or an ancestor may make its subpages' files without volume.write (forge 35a-3)", true)},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, ""),
				filePin("file", "File", "The new file {volumeId, path}, for the page's file field", false)},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			volume, _ := cognition.Get[string](in, "volume")
			page, _ := cognition.Get[string](in, "page")
			template, _ := cognition.Get[string](in, "template")
			markdown, _ := cognition.Get[string](in, "markdown")
			d := deps()
			var content []byte
			if from, ok := fileOf(in["from"]); ok {
				raw, err := d.ReadPageFile(x.ServiceArgs, from)
				if err != nil {
					return nil, "", err
				}
				content = raw
			} else if template != "" {
				_, raw, ok := docs.BuiltinTemplate(template)
				if !ok {
					return nil, "", fmt.Errorf("there is no built-in template %q", template)
				}
				content = raw
			} else if markdown != "" {
				content = docs.MarkdownDocument(markdown)
			}
			args := x.ServiceArgs
			// A Member of the parent page makes its subpage's file as the docs
			// service: the page command still decides whether the page is added
			if parent := recordOf(in["parent"]); parent != nil && !docs.MayUse(x.Context(), x.Principal, volume, "write") &&
				docs.MayPage(x.Context(), x.Principal, volume, parent, "write") {
				args = features.ServiceArgs{Ctx: x.Context(), Principal: features.ServicePrincipalFor(x.Principal.TenantID, "docs"), Meta: x.Meta}
			}
			f, err := d.CreatePageFile(args, volume, page, content)
			if err != nil {
				return nil, "", err
			}
			return cognition.Values{"file": map[string]any{"volumeId": f.VolumeID, "path": f.Path}}, cognition.Then, nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: RemovePageFileID, Source: source, Order: 1210}, Title: "Remove page file", Category: "Docs",
		Description: "Deletes a page's document file (pages/<page>.doc.json; no other file) for good, as the run's principal, who needs volume.write, or the docs app's own trigger (the purge of old trash). A file already gone is no error (forge 35a-2).",
		Example:     "Remove page file for each page trashed more than trashDays ago, then Delete record",
		Tags:        []string{"docs", "page", "volume", "file", "purge", "delete"},
		Kinds:       effectKinds, Effects: true, External: true,
		Pins: cognition.Pins{
			In:  []cognition.Pin{cognition.ExecPin(cognition.Then, ""), filePin("file", "File", "The page's file {volumeId, path}", false)},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			f, ok := fileOf(in["file"])
			if !ok {
				return nil, "", fmt.Errorf("give the page's file {volumeId, path}")
			}
			if err := deps().RemovePageFile(x.ServiceArgs, f); err != nil {
				return nil, "", err
			}
			return cognition.Values{}, cognition.Then, nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: MayUseVolumeID, Source: source, Order: 1220}, Title: "May use Volume", Category: "Docs",
		Description: "Whether the run's principal may read, comment on or change a Volume's pages: through volume.read or volume.write on the Volume, the floor of its pages' access (forge 35a-2), or, given a page, through a page role (Member changes, Commenter comments, Guest reads) held on the page or one of its ancestors (forge 35a-3). A page command refuses without write.",
		Example:     "May use Volume write on the page's volume with the page's record, then Reject when it is false",
		Tags:        []string{"docs", "volume", "access", "rbac", "permission"},
		Volatile:    true,
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.DataPin("volume", "Volume", "string", "The Volume's id"),
				{ID: "access", Name: "Access", Type: "string", Optional: true, Description: "read, comment or write; read when empty"},
				{ID: "page", Name: "Page", Type: "json", Optional: true, Description: "A page's record ({_id, volume, ancestors}): a page role on it or an ancestor counts too; the Volume's grants alone when unconnected or empty"}},
			Out: []cognition.Pin{cognition.DataPin("allowed", "Allowed", "bool", "Whether the principal holds it")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			volume, _ := cognition.Get[string](in, "volume")
			access, _ := cognition.Get[string](in, "access")
			if access == "" {
				access = "read"
			}
			return cognition.Values{"allowed": docs.MayPage(x.Context(), x.Principal, volume, recordOf(in["page"]), access)}, "", nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: VisiblePagesID, Source: source, Order: 1230}, Title: "Visible pages", Category: "Docs",
		Description: "Keeps the pages the run's principal may read (forge 35a-3): all of them with volume.read on the Volume, else those with a page role (Member, Commenter or Guest) held on the page or one of its ancestors. With own, only the pages whose role is held on the page itself, the tops of what is shared with them (the Shared list).",
		Example:     "Visible pages of a level's records before Return, so a guest sees only the subpages shared with them",
		Tags:        []string{"docs", "page", "access", "sharing", "filter"},
		Volatile:    true,
		Pins: cognition.Pins{
			In: []cognition.Pin{{ID: "records", Name: "Pages", Type: "json", Description: "Page records, each with _id, volume and ancestors"},
				{ID: "volume", Name: "Volume", Type: "string", Optional: true, Description: "Their Volume, whose grants let every page through; each page's own when empty"},
				{ID: "own", Name: "Own", Type: "bool", Optional: true, Description: "Only pages shared with the principal themselves, not through an ancestor, and not through the Volume"}},
			Out: []cognition.Pin{{ID: "records", Name: "Pages", Type: "json", Description: "The pages kept, in their order, each with access (write, comment or read)"}},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			volume, _ := cognition.Get[string](in, "volume")
			own, _ := cognition.Get[bool](in, "own")
			list, _ := in["records"].([]any)
			if list == nil {
				raw, _ := json.Marshal(in["records"])
				_ = json.Unmarshal(raw, &list)
			}
			out := []any{}
			for _, v := range list {
				page := recordOf(v)
				if page == nil {
					continue
				}
				vol := volume
				if vol == "" {
					vol = fmt.Sprint(page["volume"])
				}
				var access string
				if own {
					access = docs.SharedAccess(x.Context(), x.Principal, page)
				} else {
					access = docs.PageAccess(x.Context(), x.Principal, vol, page)
				}
				if access == "" {
					continue
				}
				kept := make(map[string]any, len(page)+1)
				for k, v := range page {
					kept[k] = v
				}
				kept["access"] = access
				out = append(out, kept)
			}
			return cognition.Values{"records": out}, "", nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: TemplatesID, Source: source, Order: 1240}, Title: "Built-in templates", Category: "Docs",
		Description: "The built-in page templates (forge 35a-3): SOP, Meeting notes, Project brief and Policy, each {id: builtin:<name>, title, icon, description}; createPage takes the id as its template.",
		Example:     "Built-in templates joined with a Volume's template pages for the template gallery",
		Tags:        []string{"docs", "template", "page"},
		Pins: cognition.Pins{
			Out: []cognition.Pin{{ID: "templates", Name: "Templates", Type: "json", Description: "[{id, title, icon, description}]"}},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			out := make([]any, 0, len(docs.Templates))
			for _, t := range docs.Templates {
				out = append(out, map[string]any{"id": t.ID, "title": t.Title, "icon": t.Icon, "description": t.Description, "builtin": true})
			}
			return cognition.Values{"templates": out}, "", nil
		},
	})
}

// recordOf reads a record value as a map, nil when it is none.
func recordOf(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// fileOf reads a volumeFile value.
func fileOf(v any) (docs.File, bool) {
	if v == nil {
		return docs.File{}, false
	}
	raw, _ := json.Marshal(v)
	var f docs.File
	if json.Unmarshal(raw, &f) != nil || f.VolumeID == "" || f.Path == "" {
		return docs.File{}, false
	}
	return f, true
}
