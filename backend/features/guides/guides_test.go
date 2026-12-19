package guides_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/guides"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
)

type stack struct {
	deps *guides.Deps
	t    *testing.T
	bus  *bus.Bus
	p    *project.Projections
	n    int
}

func newStack(t *testing.T) *stack {
	reg := extensions.NewRegistry()
	var deps guides.Deps
	guides.ContributeAccess(reg)
	guides.Contribute(reg, func() guides.Deps { return deps })
	srv := natsd.StartTest(t)
	p := project.New(srv.JS(), reg)
	t.Cleanup(p.Close)
	deps = guides.Deps{Store: p}
	return &stack{deps: &deps, t: t, bus: bus.New(p), p: p}
}

func (st *stack) send(tenant uint64, typ, target string, args any) bus.Result {
	st.t.Helper()
	st.n++
	raw, _ := json.Marshal(args)
	a := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 1, TenantID: tenant}}
	return st.bus.Execute(bus.Request{ServiceArgs: a, ID: fmt.Sprintf("t%d", st.n), Type: typ, Target: target, Args: raw})
}

func (st *stack) ok(typ, target string, args any) bus.Result {
	st.t.Helper()
	res := st.send(1, typ, target, args)
	if res.Common.Code >= 300 {
		st.t.Fatalf("%s %s: %s %+v", typ, target, res.Common.Message, res.Problems)
	}
	return res
}

func (st *stack) guide(tenant uint64, id string, seq uint64) guides.Guide {
	st.t.Helper()
	v, err := st.p.WaitFor(context.Background(), tenant, guides.Projector, guides.TargetType+"."+id, seq, 3*time.Second)
	if err != nil {
		st.t.Fatal(err)
	}
	var g guides.Guide
	_ = json.Unmarshal(v.Value, &g)
	return g
}

type m = map[string]any

func TestGuideDraftAndPublish(t *testing.T) {
	st := newStack(t)
	res := st.ok("guide.create", "", m{"title": "Create a lesson"})
	if res.Target != "create-a-lesson" {
		t.Fatalf("the id made from the title is %q", res.Target)
	}
	id := res.Target
	st.ok("guide.addStep", id, m{"step": m{"do": "click", "anchor": "ui:lessons.addLesson"}})
	st.ok("guide.addStep", id, m{"step": m{"do": "read", "say": "That is all."}})
	st.ok("guide.addStep", id, m{"step": m{"id": "open", "do": "click", "anchor": "editors:open-messaging", "say": "Open **Messaging**", "until": m{"kind": "tabOpen", "tab": "app:messaging:main"}}, "after": ""})
	res = st.ok("guide.setNarration", id, m{"step": "open", "text": "First open Messaging. It lists your spaces."})
	g := st.guide(1, id, res.Seq)
	if ids := []string{g.Steps[0].ID, g.Steps[1].ID, g.Steps[2].ID}; strings.Join(ids, ",") != "open,s1,s2" {
		t.Fatalf("steps %v", ids)
	}
	if g.Steps[0].Narration == nil || len(g.Steps[0].Narration.Segments) != 2 {
		t.Fatalf("the narration is %+v", g.Steps[0].Narration)
	}

	// Malformed steps are refused at once
	bad := st.send(1, "guide.addStep", id, m{"step": m{"do": "dock", "anchor": "dock:chat:middle"}})
	if bad.Common.Code < 400 || len(bad.Problems) == 0 || bad.Problems[0].Path != "args.step.anchor" {
		t.Fatalf("a bad anchor gave %d %+v", bad.Common.Code, bad.Problems)
	}
	bad = st.send(1, "guide.addStep", id, m{"step": m{"do": "click", "anchor": "nowhere"}})
	if bad.Common.Code < 400 {
		t.Fatal("a mark no page draws was taken")
	}

	// Unfinished steps keep it from being published, by path
	pub := st.send(1, "guide.publish", id, m{"rev": g.Rev})
	if pub.Common.Code < 400 {
		t.Fatal("an unfinished guide was published")
	}
	paths := map[string]bool{}
	for _, p := range pub.Problems {
		paths[p.Path] = true
	}
	if !paths["steps.1.say"] || !paths["steps.1.until"] {
		t.Fatalf("problems %+v", pub.Problems)
	}
	st.ok("guide.updateStep", id, m{"id": "s1", "say": "Press **New lesson**", "until": m{"kind": "command", "command": "nexus.lesson.add"}})
	// A command no one can send is a problem
	res = st.ok("guide.setCue", id, m{"step": "open", "cue": m{"id": "c1", "at": m{"segment": "s2"}, "show": "pointer"}})
	g = st.guide(1, id, res.Seq)
	pub = st.send(1, "guide.publish", id, m{"rev": g.Rev})
	if pub.Common.Code < 400 || !strings.Contains(fmt.Sprint(pub.Problems), "no command nexus.lesson.add") {
		t.Fatalf("publish gave %d %+v", pub.Common.Code, pub.Problems)
	}
	res = st.ok("guide.updateStep", id, m{"id": "s1", "until": m{"kind": "shown", "anchor": "ui:lessons.lesson.title"}})
	g = st.guide(1, id, res.Seq)
	if stale := st.send(1, "guide.publish", id, m{"rev": g.Rev - 1}); stale.Common.Code < 400 {
		t.Fatal("a stale rev was published")
	}
	res = st.ok("guide.publish", id, m{"rev": g.Rev})
	g = st.guide(1, id, res.Seq)
	if g.Published == nil || g.Published.Version != 1 || len(g.Published.Content.Steps) != 3 || g.Published.Rev != g.Rev {
		t.Fatalf("published %+v", g.Published)
	}

	// The draft moves on; the published version stays
	res = st.ok("guide.removeStep", id, m{"id": "s2"})
	g = st.guide(1, id, res.Seq)
	if len(g.Steps) != 2 || len(g.Published.Content.Steps) != 3 {
		t.Fatalf("draft %d steps, published %d", len(g.Steps), len(g.Published.Content.Steps))
	}
}

func TestGuideImportAndGlobal(t *testing.T) {
	st := newStack(t)
	content := m{"title": "Open the chat", "steps": []m{{"do": "click", "anchor": "editors:open-chat", "say": "Open **Chat**", "until": m{"kind": "tabOpen", "tab": "chat"}}}}
	res := st.send(features.GlobalTenantID, "guide.import", "", m{"content": content})
	if res.Common.Code >= 300 {
		t.Fatalf("import: %s %+v", res.Common.Message, res.Problems)
	}
	g := st.guide(features.GlobalTenantID, "open-the-chat", res.Seq)
	if g.Title != "Open the chat" || len(g.Steps) != 1 || g.Steps[0].ID != "s1" {
		t.Fatalf("imported %+v", g)
	}
	if _, ok, _ := st.p.Get(context.Background(), 1, guides.Projector, "guide.open-the-chat"); ok {
		t.Fatal("a global guide is in tenant 1")
	}
	// A second import of the same title makes another id
	res = st.send(features.GlobalTenantID, "guide.import", "", m{"content": content})
	if res.Target != "open-the-chat-2" {
		t.Fatalf("second import's id %q", res.Target)
	}
}

func TestCheck(t *testing.T) {
	cmds := guides.Catalog{Command: func(n string) bool { return n == "bp.addNode" }}
	c := guides.Content{Title: "Dock", Steps: []guides.Step{
		{ID: "a", Do: "dock", Anchor: "editors:open-chat", To: "tab:chat", Say: "Dock it", Until: &guides.Until{Kind: "tabDocked", Tab: "chat"}},
		{ID: "b", Do: "connect", Anchor: "graph:g/node:n1", To: "graph:g/node:n2/pin:in:x", Say: "Join", Until: &guides.Until{Kind: "command", Command: "bp.connect"}},
		{ID: "c", Do: "wait", Say: "Wait", Until: &guides.Until{Kind: "command", Command: "bp.addNode"}, Cues: []guides.Cue{{ID: "x", At: guides.At{Segment: "nope"}, Show: "pointer"}}},
	}}
	got := map[string]bool{}
	for _, p := range guides.Check(c, cmds) {
		got[p.Path] = true
	}
	for _, want := range []string{"steps.0.anchor", "steps.0.to", "steps.0.until", "steps.1", "steps.1.until.command", "steps.2.cues.0"} {
		if !got[want] {
			t.Errorf("no problem at %s (got %v)", want, got)
		}
	}
	_ = live.Problem{}
}
