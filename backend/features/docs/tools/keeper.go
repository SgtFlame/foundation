package docstools

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/docs"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	livetools "github.com/SgtFlame/foundation/backend/features/live/tools"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// The page keeper's tools (forge 62m-2a). docs.keep, docs.keeper.remove
// and docs.keeper.wrote are the docs app's commands, so their tools are
// the command tools.
const (
	KeeperDescribeID = "docs.keeper.describe"
	KeeperWriteID    = "docs.keeper.write"
	EntityKeeper     = "docsKeeper"
)

// Keeper is a page keeper's record as its tools read it.
type Keeper struct {
	ID           string            `json:"id"`
	Page         string            `json:"page"`
	Name         string            `json:"name"`
	Sections     []string          `json:"sections"`
	Sources      json.RawMessage   `json:"sources,omitempty"`
	Mode         string            `json:"mode"`
	Schedule     string            `json:"schedule"`
	Hour         float64           `json:"hour"`
	Zone         string            `json:"zone"`
	Instructions string            `json:"instructions"`
	Level        string            `json:"level"`
	Enabled      bool              `json:"enabled"`
	SetBy        string            `json:"setBy"`
	Written      map[string]string `json:"written"`
	LastRunAt    string            `json:"lastRunAt,omitempty"`
	Report       string            `json:"report,omitempty"`
}

// ReadKeeper is the page's keeper as args' principal may read it; false
// when it has none (or may not see it).
func ReadKeeper(args features.ServiceArgs, d Deps, page string) (Keeper, bool, error) {
	if d.Records.Projections == nil {
		return Keeper{}, false, errors.New("pages are not available here")
	}
	if !validID(page) {
		return Keeper{}, false, fmt.Errorf("there is no page %q", page)
	}
	r, _, err := data.Get(args, d.Records, EntityKeeper, page)
	if err != nil || r == nil {
		return Keeper{}, false, nil
	}
	raw, _ := json.Marshal(r)
	var k Keeper
	if err := json.Unmarshal(raw, &k); err != nil {
		return Keeper{}, false, fmt.Errorf("the keeper of page %q is not readable", page)
	}
	k.ID = page
	return k, true, nil
}

// KeeperSection is one of a page's sections as docs.keeper.describe gives
// it: whether the keeper owns it, and whether a person changed it since
// the keeper last wrote it.
type KeeperSection struct {
	Heading string `json:"heading"`
	Level   int    `json:"level"`
	Owned   bool   `json:"owned"`
	Changed bool   `json:"changed,omitempty"`
	// Pending: it still holds the keeper's earlier suggestion (62m-2b)
	Pending bool   `json:"pending,omitempty"`
	Text    string `json:"text,omitempty"`
}

// Changed tells whether a section's text differs from what the keeper
// last wrote there (an owned section it never wrote counts as changed
// when it holds text, since a person wrote it).
func (k Keeper) Changed(s prosemirror.Section) bool {
	if h, ok := k.Written[s.Heading]; ok {
		return h != s.Hash
	}
	return s.Text != ""
}

// Describe is docs.keeper.describe: the keeper and the page's sections.
func Describe(args features.ServiceArgs, d Deps, page string) (map[string]any, error) {
	k, ok, err := ReadKeeper(args, d, page)
	if err != nil {
		return nil, err
	}
	_, doc, err := PageDoc(args, d, page)
	if err != nil {
		return nil, err
	}
	var sections []KeeperSection
	found := map[string]bool{}
	for _, s := range prosemirror.Sections(doc) {
		owned := ok && slices.Contains(k.Sections, s.Heading)
		found[s.Heading] = true
		ks := KeeperSection{Heading: s.Heading, Level: s.Level, Owned: owned}
		if owned {
			ks.Changed, ks.Text = k.Changed(s), s.Text
			ks.Pending = prosemirror.HasSuggestionsBy(doc.Content[s.Index+1:s.End], "agent:"+page)
		}
		sections = append(sections, ks)
	}
	out := map[string]any{"page": page, "sections": sections}
	if !ok {
		out["keeper"] = nil
		return out, nil
	}
	var missing []string
	for _, h := range k.Sections {
		if !found[h] {
			missing = append(missing, h)
		}
	}
	out["keeper"] = k
	if len(missing) > 0 {
		out["missing"] = missing // owned headings the page no longer has
	}
	return out, nil
}

// PageDoc is a page and its document as args' principal may read them.
func PageDoc(args features.ServiceArgs, d Deps, id string) (map[string]any, prosemirror.Node, error) {
	page, raw, err := readPage(args, d, id)
	if err != nil {
		return nil, prosemirror.Node{}, err
	}
	doc, err := prosemirror.Parse(raw)
	if err != nil {
		return nil, prosemirror.Node{}, fmt.Errorf("the page's document is not readable")
	}
	return page, doc, nil
}

// KeeperWrite is what docs.keeper.write did.
type KeeperWrite struct {
	Section string `json:"section"`
	Direct  bool   `json:"direct"`
	Live    bool   `json:"live"`
	Hash    string `json:"hash"`
}

// Write is docs.keeper.write: the keeper of page replaces the body of a
// section it owns by markdown, directly when it is in edit mode, nobody
// changed the section since it last wrote it and nobody has the page
// open; else as its suggestion. It records the hash of what it wrote.
func Write(call tools.Call, d Deps, page, section, markdown string) (KeeperWrite, error) {
	p := call.Principal
	if p.Kind != features.PrincipalAgent || strconv.FormatUint(p.AgentID, 10) != page {
		return KeeperWrite{}, errors.New("only the page's keeper writes its sections")
	}
	if d.Collab == nil || d.Bus == nil || d.Bus() == nil {
		return KeeperWrite{}, errors.New("documents cannot be edited here")
	}
	k, ok, err := ReadKeeper(call.ServiceArgs, d, page)
	if err != nil {
		return KeeperWrite{}, err
	}
	section = strings.TrimSpace(section)
	if !ok || !k.Enabled {
		return KeeperWrite{}, fmt.Errorf("page %q has no keeper that runs", page)
	}
	if !slices.Contains(k.Sections, section) {
		return KeeperWrite{}, fmt.Errorf("the keeper does not own the section %q; it owns %s", section, strings.Join(k.Sections, ", "))
	}
	_, doc, err := PageDoc(call.ServiceArgs, d, page)
	if err != nil {
		return KeeperWrite{}, err
	}
	s, err := prosemirror.FindSection(doc, section)
	if err != nil {
		return KeeperWrite{}, err
	}
	if prosemirror.HasSuggestionsBy(doc.Content[s.Index+1:s.End], "agent:"+page) {
		return KeeperWrite{}, fmt.Errorf("the section %q still holds your earlier suggestion: a person must accept or reject it first", section)
	}
	by := SuggestedBy(call, d)
	if by.Name == "" {
		by.Name = k.Name
	}
	blocks := prosemirror.SuggestedBlocks(markdown, by.Edit(0))
	if len(blocks) == 0 {
		return KeeperWrite{}, errors.New("the markdown has no text to write")
	}
	plain := prosemirror.AcceptSuggestions(prosemirror.Node{Type: "doc", Content: blocks}, prosemirror.SuggestionsBy(by))
	hash := prosemirror.HashText(prosemirror.SectionText(plain.Content))
	if hash == s.Hash {
		return KeeperWrite{Section: section, Hash: hash}, nil // nothing to change
	}
	ref, _ := json.Marshal(map[string]string{"page": page})
	resp := d.Collab.SuggestDoc(collabservice.SuggestDocArgs{ServiceArgs: call.ServiceArgs, Kind: docs.DocumentKind, Ref: ref,
		Edits: []prosemirror.SuggestEdit{{Section: section, Blocks: blocks}}, By: by, Direct: k.Mode == "edit" && !k.Changed(s)})
	if resp.Common.Code >= 300 {
		return KeeperWrite{}, errors.New(resp.Common.Message)
	}
	args, _ := json.Marshal(map[string]any{"written": map[string]string{section: hash}})
	res := d.Bus().Execute(bus.Request{ServiceArgs: call.ServiceArgs, ID: "keeper-" + page + "-" + by.ID + "-" + hash, Type: "docs.keeper.wrote", Target: page, Args: args,
		RequestID: livetools.RequestOf(call), Actor: livetools.ActorOf(call)})
	if res.Common.Code >= 300 {
		return KeeperWrite{}, fmt.Errorf("the section was written but not recorded: %s", res.Common.Message)
	}
	return KeeperWrite{Section: section, Direct: resp.Direct, Live: resp.Live, Hash: hash}, nil
}

func contributeKeeper(reg *extensions.Registry, deps func() Deps) {
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: KeeperDescribeID, Order: 1226, Source: source},
		Title:       "Describe a Docs page's keeper",
		Description: "Gives a Docs page's keeper (the agent keeping it current: its name, owned sections, sources, mode, schedule, instructions and last report) and the page's sections by heading, each marked owned and, when owned, whether a person changed it since the keeper last wrote it and whether it still holds the keeper's earlier suggestion (pending). keeper is null when the page has none; set one with docs.keep.",
		Input:       json.RawMessage(`{"type":"object","properties":{"page":{"type":"string","minLength":1,"description":"The page's id"}},"required":["page"]}`),
		Effect:      tools.EffectRead,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[struct{ Page string }](call)
			if err != nil {
				return tools.Result{}, err
			}
			out, err := Describe(call.ServiceArgs, deps(), a.Page)
			if err != nil {
				return tools.Result{}, err
			}
			summary := "The page has no keeper"
			if k, ok := out["keeper"].(Keeper); ok {
				summary = fmt.Sprintf("%s keeps %d sections (%s)", k.Name, len(k.Sections), k.Mode)
			}
			return tools.Result{Content: out, Summary: summary}, nil
		},
	})
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: KeeperWriteID, Order: 1227, Source: source},
		Title:       "Write a section a page keeper owns",
		Description: "For a page keeper's own run only: replaces the body of a section it owns (below its heading, up to the next heading of its level) with markdown. In edit mode the section is rewritten directly when nobody changed it since the keeper last wrote it and nobody has the page open; otherwise it is a suggestion, quoting what is there. Write the whole body: lead with the point, say in a line what changed since the last run, and name the sources. Keep live tables and figures as they are by leaving them out of sections it owns.",
		Input: json.RawMessage(`{"type":"object","properties":{
 "page":{"type":"string","minLength":1,"description":"The page's id"},
 "section":{"type":"string","minLength":1,"description":"The heading of a section the keeper owns, as it reads on the page"},
 "markdown":{"type":"string","minLength":1,"description":"The section's new body in Markdown, without its heading"}},
 "required":["page","section","markdown"]}`),
		Effect: tools.EffectWrite,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[struct{ Page, Section, Markdown string }](call)
			if err != nil {
				return tools.Result{}, err
			}
			w, err := Write(call, deps(), a.Page, a.Section, a.Markdown)
			if err != nil {
				return tools.Result{}, err
			}
			how := "Suggested a new"
			if w.Direct {
				how = "Rewrote"
			}
			raw, _ := json.Marshal(w)
			var content map[string]any
			_ = json.Unmarshal(raw, &content)
			return tools.Result{Content: content, Summary: fmt.Sprintf("%s *%s*", how, a.Section)}, nil
		},
	})
}
