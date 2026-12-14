package docsapp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/cognition/engine"
	"github.com/SgtFlame/foundation/backend/features/docs"
	docsapp "github.com/SgtFlame/foundation/backend/features/docs/app"
	docstools "github.com/SgtFlame/foundation/backend/features/docs/tools"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

// The people of the sharing tests: none holds a grant on the Volume.
const (
	guest  = 3
	member = 4
)

func person(id uint64) features.ServiceArgs {
	return features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: id, TenantID: features.LocalTenantID}}
}

// appRole is the docs app's role by its id, once the install made it.
func (s *stack) appRole(role string) uint64 {
	s.t.Helper()
	var id uint64
	until(s.t, "the app role "+role, func() bool {
		all, _ := s.pol.Roles()
		for _, r := range all {
			if r.App == docsapp.AppID && r.AppRole == role {
				id = r.ID
				return true
			}
		}
		return false
	})
	return id
}

// share grants someone a page role on one page.
func (s *stack) share(who uint64, role, page string) {
	s.t.Helper()
	resource := authz.RecordResource(records.Resource(s.args().Principal, docs.EntityPage), page)
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: who, RoleID: s.appRole(role), Resource: resource, By: owner}); err != nil {
		s.t.Fatal(err)
	}
	s.pol.Changed()
}

// queryAs reads one of the app's queries once as someone.
func (s *stack) queryAs(as features.ServiceArgs, name string, params any) ([]map[string]any, string) {
	s.t.Helper()
	raw, _ := json.Marshal(params)
	v, _, failed := s.subs.Once(as, docsapp.AppID+"."+name, raw)
	if failed != nil {
		return nil, failed.Message
	}
	b, _ := json.Marshal(v)
	var out struct {
		Result []map[string]any `json:"result"`
	}
	if json.Unmarshal(b, &out) != nil {
		var list []map[string]any
		_ = json.Unmarshal(b, &list)
		return list, ""
	}
	return out.Result, ""
}

func titlesOf(list []map[string]any) []string {
	out := []string{}
	for _, r := range list {
		out = append(out, fmt.Sprint(r["title"]))
	}
	return out
}

// treeAs is a tree level's titles as someone.
func (s *stack) treeAs(who uint64, parent string) []string {
	s.t.Helper()
	list, failed := s.queryAs(person(who), "tree", map[string]any{"volume": volumeID, "parent": parent})
	if failed != "" {
		s.t.Fatalf("tree as %d: %s", who, failed)
	}
	return titlesOf(list)
}

func (s *stack) tryAs(as features.ServiceArgs, typ, target string, args any) bus.Result {
	raw, _ := json.Marshal(args)
	return s.bus.Execute(bus.Request{ServiceArgs: as, ID: fmt.Sprintf("c%d", s.n.Add(1)), Type: typ, Target: target, Args: raw})
}

func (s *stack) callAs(as features.ServiceArgs, graph string, inputs cognition.Values) cognition.Values {
	s.t.Helper()
	g := s.graphs[graph]
	res, err := s.eng.Run(engine.RunArgs{ServiceArgs: as, Graph: &g, Event: "event.call", Inputs: inputs})
	if err != nil {
		return cognition.Values{"error": err.Error()}
	}
	return res.Outputs
}

// A guest granted on a page reads it and its subpages, but not its
// siblings or its parent; moving a page out of the shared subtree takes it
// away (forge 35a-3).
func TestGuestSharing(t *testing.T) {
	s := newStack(t)
	a := s.create("", "A")
	b := s.create("", "B")
	a1 := s.create(a, "A1")
	s.create(a, "A2")
	s.create(a1, "A11")
	s.share(guest, docs.RoleGuest, a1)

	if got := s.treeAs(guest, ""); len(got) != 0 {
		t.Errorf("the guest sees the top level %v", got)
	}
	if got := s.treeAs(guest, a); !slices.Equal(got, []string{"A1"}) {
		t.Errorf("the guest sees under A %v, want only A1", got)
	}
	if got := s.treeAs(guest, a1); !slices.Equal(got, []string{"A11"}) {
		t.Errorf("the guest sees under A1 %v", got)
	}
	shared, failed := s.queryAs(person(guest), "shared", map[string]any{})
	if failed != "" || !slices.Equal(titlesOf(shared), []string{"A1"}) || shared[0]["access"] != "read" {
		t.Errorf("shared with the guest: %v %s", shared, failed)
	}
	// the owner (the Volume's grants) sees everything, with write access
	if got := s.query("tree", map[string]any{"volume": volumeID, "parent": a}); len(got) != 2 || got[0]["access"] != "write" {
		t.Errorf("the owner sees under A %v", got)
	}
	// a guest changes nothing
	if res := s.tryAs(person(guest), "docs.page.trash", a1, map[string]any{}); res.Common.Code < 300 {
		t.Errorf("the guest trashed A1")
	}

	// shared on A: A1 is the guest's through its ancestor until it moves out
	s.share(guest, docs.RoleGuest, a)
	if got := s.treeAs(guest, ""); !slices.Equal(got, []string{"A"}) {
		t.Errorf("the guest sees the top level %v, want A", got)
	}
	s.do("docs.page.move", a1, map[string]any{"parent": b})
	if got := s.treeAs(guest, a); !slices.Equal(got, []string{"A2"}) {
		t.Errorf("under A after the move %v", got)
	}
	// still shared on A1 itself: drop that grant and it is gone
	if got := s.treeAs(guest, b); !slices.Equal(got, []string{"A1"}) {
		t.Errorf("under B the guest sees %v (A1 is shared with them)", got)
	}
	grants, _ := s.pol.GrantsOf(guest)
	for _, g := range grants {
		if strings.HasSuffix(g.Resource, "/record:"+a1) {
			if _, err := s.pol.Revoke(context.Background(), nil, g.ID, owner); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.pol.Changed()
	if got := s.treeAs(guest, b); len(got) != 0 {
		t.Errorf("under B the guest still sees %v", got)
	}
	if got := s.treeAs(guest, a1); len(got) != 0 {
		t.Errorf("under A1, moved out of A, the guest still sees %v", got)
	}
}

// A member of a page adds and moves pages inside it, not outside.
func TestMemberSharing(t *testing.T) {
	s := newStack(t)
	a := s.create("", "A")
	b := s.create("", "B")
	a1 := s.create(a, "A1")
	s.share(member, docs.RoleMember, a)

	out := s.callAs(person(member), "fn-docs-createPage", cognition.Values{"volume": volumeID, "parent": a, "title": "Mine"})
	mine, _ := out["id"].(string)
	if mine == "" {
		t.Fatalf("the member could not add a subpage: %v", out)
	}
	if _, err := os.Stat(filepath.Join(s.volume, "pages", mine+".doc.json")); err != nil {
		t.Errorf("no document file: %v", err)
	}
	if got := s.treeAs(member, a); !slices.Equal(got, []string{"A1", "Mine"}) {
		t.Errorf("the member sees under A %v", got)
	}
	// at the top, or under B: refused, and no file left behind
	for _, parent := range []string{"", b} {
		out := s.callAs(person(member), "fn-docs-createPage", cognition.Values{"volume": volumeID, "parent": parent, "title": "Elsewhere"})
		if out["id"] != nil {
			t.Errorf("the member added a page under %q: %v", parent, out)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(s.volume, "pages")); len(entries) != 4 {
		t.Errorf("%d files in pages/, want 4", len(entries))
	}
	// moves within A are allowed, out of it refused
	if res := s.tryAs(person(member), "docs.page.move", mine, map[string]any{"parent": a1}); res.Common.Code >= 300 {
		t.Errorf("the member could not move inside A: %s", res.Common.Message)
	}
	if res := s.tryAs(person(member), "docs.page.move", a1, map[string]any{"parent": b}); res.Common.Code < 300 {
		t.Errorf("the member moved A1 under B")
	}
	if res := s.tryAs(person(member), "docs.page.move", a1, map[string]any{}); res.Common.Code < 300 {
		t.Errorf("the member moved A1 to the top")
	}
	if res := s.tryAs(person(member), "docs.page.trash", a1, map[string]any{}); res.Common.Code >= 300 {
		t.Errorf("the member could not trash A1: %s", res.Common.Message)
	}
	if res := s.tryAs(person(member), "docs.page.trash", b, map[string]any{}); res.Common.Code < 300 {
		t.Errorf("the member trashed B")
	}
}

// A link added and saved appears in the target's backlinks; removing it
// removes the backlink (forge 35a-3).
func TestBacklinks(t *testing.T) {
	s := newStack(t)
	a := s.create("", "A")
	b := s.create("", "B")
	c := s.create("", "C")
	save := func(page, doc string) {
		file := filepath.Join(s.volume, "pages", page+".doc.json")
		if err := os.WriteFile(file, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		s.events.Publish(volumeservice.FileEvent{Op: volumeservice.FileChanged, File: file})
	}
	backlinks := func(page string) []string {
		return titlesOf(s.query("backlinks", map[string]any{"page": page}))
	}
	save(b, `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"see A","marks":[{"type":"link","attrs":{"href":"workbench:docsPage/`+a+`"}}]}]}]}}`)
	save(c, `{"format":1,"doc":{"type":"doc","content":[{"type":"pageLink","attrs":{"page":"`+a+`","title":"A"}}]}}`)
	until(t, "B and C link to A", func() bool { return slices.Equal(backlinks(a), []string{"B", "C"}) })
	save(b, `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"no link"}]}]}}`)
	until(t, "only C links to A", func() bool { return slices.Equal(backlinks(a), []string{"C"}) })
	// a guest sees the backlinks they may read
	s.share(guest, docs.RoleGuest, b)
	if got, _ := s.queryAs(person(guest), "backlinks", map[string]any{"page": a}); len(got) != 0 {
		t.Errorf("the guest sees backlinks %v", titlesOf(got))
	}
}

// Pages start from built-in templates or Markdown, and the templates query
// lists the built-in ones before the Volume's template pages.
func TestTemplates(t *testing.T) {
	s := newStack(t)
	out := s.call("fn-docs-createPage", cognition.Values{"volume": volumeID, "template": "builtin:sop"})
	sop, _ := out["id"].(string)
	if sop == "" {
		t.Fatalf("from the SOP template: %v", out)
	}
	raw, _ := os.ReadFile(filepath.Join(s.volume, "pages", sop+".doc.json"))
	if !strings.Contains(string(raw), "Procedure") {
		t.Errorf("the SOP's document: %s", raw)
	}
	if s.page(sop)["title"] != "Standard operating procedure" {
		t.Errorf("title %v", s.page(sop)["title"])
	}
	out = s.call("fn-docs-createPage", cognition.Values{"volume": volumeID, "title": "Notes", "markdown": "# Notes\n\n- [ ] Call Ana"})
	notes, _ := out["id"].(string)
	raw, _ = os.ReadFile(filepath.Join(s.volume, "pages", notes+".doc.json"))
	if !strings.Contains(string(raw), `"taskItem"`) || !strings.Contains(string(raw), "Call Ana") {
		t.Errorf("the Markdown page's document: %s", raw)
	}
	if out := s.callAs(s.args(), "fn-docs-createPage", cognition.Values{"volume": volumeID, "template": "builtin:nope"}); out["id"] != nil {
		t.Errorf("an unknown built-in template made a page: %v", out)
	}
	mine := s.create("", "Our template")
	s.do("record.update", mine, map[string]any{"entity": docs.EntityPage, "set": map[string]any{"template": true}})
	time.Sleep(50 * time.Millisecond)
	list := s.query("templates", map[string]any{"volume": volumeID})
	got := titlesOf(list)
	want := []string{"Standard operating procedure", "Meeting notes", "Project brief", "Policy", "Tutorial", "How-to guide", "Reference", "Explanation", "Release notes", "Decision record", "House style", "Positioning", "Messaging", "Battlecard", "Ideal customer profile", "Social media strategy", "Our template"}
	if !slices.Equal(got, want) {
		t.Errorf("templates %v, want %v", got, want)
	}
}

// A page's room lets in whom the page is shared with, read-only but for
// members, and nobody once the page leaves what was shared (forge 35a-3).
func TestPageRoom(t *testing.T) {
	s := newStack(t)
	a := s.create("", "A")
	b := s.create("", "B")
	a1 := s.create(a, "A1")
	s.share(guest, docs.RoleGuest, a)
	s.share(member, docs.RoleMember, a)
	reg := extensions.NewRegistry()
	docs.ContributeCollab(reg, func() docs.CollabDeps { return docs.CollabDeps{Root: s.root, Records: s.data} })
	kind := collabservice.DocumentKinds.All(reg)[0]
	_ = s.page(a1) // settled
	doc, failed := kind.Open(person(guest), json.RawMessage(`{"page":"`+a1+`"}`))
	if failed != nil {
		t.Fatalf("open: %s", failed.Message)
	}
	fd, ok := doc.(collabservice.FileDocument)
	if !ok || fd.File() != filepath.Join(s.volume, "pages", a1+".doc.json") {
		t.Fatalf("the page's room is not its file's: %v", doc)
	}
	check := func(who uint64) (bool, bool) {
		ro, failed := doc.Access(person(who))
		return ro, failed == nil
	}
	if ro, in := check(guest); !in || !ro {
		t.Errorf("the guest: in %v, read-only %v", in, ro)
	}
	if ro, in := check(member); !in || ro {
		t.Errorf("the member: in %v, read-only %v", in, ro)
	}
	if _, in := check(9); in {
		t.Errorf("a stranger was let in")
	}
	if ro, in := check(owner); !in || ro {
		t.Errorf("the owner: in %v, read-only %v", in, ro)
	}
	s.do("docs.page.move", a1, map[string]any{"parent": b})
	_ = s.page(a1)
	if _, in := check(guest); in {
		t.Errorf("the guest is still let in after A1 left A")
	}
}

// docs.read gives a page's Markdown and blocks to who may read it, and
// says nothing of a page hidden from them (forge 35a-3); the page is a
// passage to cite (forge 35e).
func TestReadTool(t *testing.T) {
	s := newStack(t)
	out := s.call("fn-docs-createPage", cognition.Values{"volume": volumeID, "title": "Handbook", "markdown": "# Handbook\n\nWelcome."})
	page, _ := out["id"].(string)
	other := s.create("", "Secret")
	s.share(guest, docs.RoleGuest, page)
	d := docstools.Deps{Root: s.root, Records: s.data}
	got, err := docstools.Read(person(guest), d, page)
	if err != nil || !strings.Contains(fmt.Sprint(got["markdown"]), "Welcome.") || got["access"] != "read" {
		t.Fatalf("read as the guest: %v %v", got, err)
	}
	if blocks, _ := got["blocks"].([]prosemirror.Block); len(blocks) != 2 {
		t.Errorf("blocks %v", got["blocks"])
	}
	// The page is one passage to cite, opening its tab (forge 35e)
	seg, ok := docstools.PageSegment(s.root, person(guest).Principal, got)
	if !ok || seg.Title != "Handbook" || !strings.Contains(seg.Text, "Welcome.") || seg.Location.Link != "workbench:docsPage/"+page ||
		seg.Location.RecordID != page || !strings.HasSuffix(seg.Location.Path, "/pages/"+page+".doc.json") || seg.Location.StartLine != 1 || seg.Location.EndLine < 3 {
		t.Errorf("the page's passage: %+v %v", seg, ok)
	}
	if _, err := docstools.Read(person(guest), d, other); err == nil || !strings.Contains(err.Error(), "there is no page") {
		t.Errorf("a hidden page: %v", err)
	}
}
