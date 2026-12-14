package docsapp_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/cognition/engine"
	"github.com/SgtFlame/foundation/backend/features/docs"
	docstools "github.com/SgtFlame/foundation/backend/features/docs/tools"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// A page keeper (forge 62m-2a): docs.keep makes it, its trigger makes its
// agent a member of the page; it suggests over a section a person wrote,
// rewrites one nobody changed since it last wrote it, suggests again once
// a person changes it, and only it may write; removing it takes its
// access back.
func TestPageKeeper(t *testing.T) {
	s := newStack(t)
	s.runTriggers()
	s.rooms()
	authz.SetAgents(data.Agents{Deps: func() data.Deps { return s.data }})
	t.Cleanup(func() { authz.SetAgents(nil) })
	page := s.create("", "GTM plan")
	file := filepath.Join(s.volume, docs.PagesFolder, page+".doc.json")
	writeDoc := func(doc prosemirror.Node) {
		raw, _ := json.Marshal(map[string]any{"format": 1, "doc": doc})
		if err := os.WriteFile(file, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	readDoc := func() prosemirror.Node {
		raw, _ := os.ReadFile(file)
		doc, err := prosemirror.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	writeDoc(prosemirror.FromMarkdown("## Where it stands\n\nTwo campaigns live.\n\n## Still open\n\nPricing."))

	// Only someone who may change the page sets one, and only a person
	if res := s.tryAs(person(8), "docs.keep", page, map[string]any{"sections": []string{"Where it stands"}}); res.Common.Code < 300 {
		t.Fatal("a stranger set a keeper")
	}
	s.do("docs.keep", page, map[string]any{"name": "Plan keeper", "sections": []string{"Where it stands"}, "mode": "edit", "schedule": "daily", "hour": 8, "zone": "America/Chicago"})
	d := docstools.Deps{Root: s.root, Records: s.data, Collab: s.collab, Bus: func() *bus.Bus { return s.bus }}
	id, _ := strconv.ParseUint(page, 10, 64)
	agent := features.ServiceArgs{Ctx: s.args().Ctx, Principal: features.AgentPrincipal(features.LocalTenantID, id, 1)}
	member := func() bool { return authz.HasRole(agent.Ctx, agent.Principal, docs.RoleMember, page) }
	until(t, "the keeper's agent is a member of its page", member)

	out, err := docstools.Describe(s.args(), d, page)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := out["keeper"].(docstools.Keeper)
	if k.Name != "Plan keeper" || k.Mode != "edit" || !k.Enabled || k.Schedule != "daily" {
		t.Fatalf("the keeper %+v", out["keeper"])
	}
	secs := out["sections"].([]docstools.KeeperSection)
	if len(secs) != 2 || !secs[0].Owned || !secs[0].Changed || secs[1].Owned {
		t.Fatalf("the sections %+v", secs)
	}

	call := tools.Call{ServiceArgs: agent}
	// A person wrote it: a suggestion, the text as it reads unchanged
	w, err := docstools.Write(call, d, page, "Where it stands", "Three campaigns live; the launch is on track.")
	if err != nil || w.Direct {
		t.Fatalf("first write %+v %v", w, err)
	}
	if s, _ := prosemirror.FindSection(readDoc(), "Where it stands"); s.Text != "Two campaigns live." {
		t.Fatalf("the suggestion changed the text: %q", s.Text)
	}
	// Accepted, it is the keeper's: the next write is direct
	writeDoc(prosemirror.AcceptSuggestions(readDoc(), func(string) bool { return true }))
	until(t, "the keeper's record holds what it wrote", func() bool {
		k, _, _ := docstools.ReadKeeper(s.args(), d, page)
		return k.Written["Where it stands"] == w.Hash && k.LastRunAt != ""
	})
	w, err = docstools.Write(call, d, page, "Where it stands", "Four campaigns live.")
	if err != nil || !w.Direct {
		t.Fatalf("second write %+v %v", w, err)
	}
	doc := readDoc()
	if md := prosemirror.Markdown(doc); strings.Contains(md, "Three") || !strings.Contains(md, "Four campaigns live.") || strings.Contains(string(mustJSON(doc)), `"insertion"`) || !strings.Contains(md, "Pricing.") {
		t.Fatalf("the direct write: %s", mustJSON(doc))
	}
	// A person changes it: a suggestion again
	until(t, "the second write recorded", func() bool {
		k, _, _ := docstools.ReadKeeper(s.args(), d, page)
		return k.Written["Where it stands"] == w.Hash
	})
	writeDoc(prosemirror.FromMarkdown("## Where it stands\n\nFour campaigns live, one paused.\n\n## Still open\n\nPricing."))
	if w, err = docstools.Write(call, d, page, "Where it stands", "Five campaigns live."); err != nil || w.Direct {
		t.Fatalf("a write over a person's change %+v %v", w, err)
	}
	// Only the keeper writes, only its own sections, and only it records
	if _, err := docstools.Write(call, d, page, "Still open", "Nothing."); err == nil {
		t.Error("the keeper wrote a section it does not own")
	}
	if _, err := docstools.Write(tools.Call{ServiceArgs: s.args()}, d, page, "Where it stands", "Mine."); err == nil {
		t.Error("a person wrote as the keeper")
	}
	if res := s.try("docs.keeper.wrote", page, map[string]any{"written": map[string]string{"Where it stands": "x"}}); res.Common.Code < 300 {
		t.Error("a person recorded the keeper's writing")
	}

	// Removed, its agent is no longer a member of the page
	s.do("docs.keeper.remove", page, map[string]any{})
	defer func() {
		if t.Failed() {
			s.dumpJobs()
		}
	}()
	until(t, "the keeper's agent loses its page", func() bool { return !member() })
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

// A page keeper's runs (forge 62m-2b): docs.keeper.run runs it once as
// itself, its agent reading the page and suggesting over a section a
// person wrote, its report kept; a comment that names it wakes it to
// answer in the comment's thread, once; its hour runs it when due.
func TestKeeperRuns(t *testing.T) {
	s := newStack(t)
	s.runTriggers()
	s.rooms()
	authz.SetAgents(data.Agents{Deps: func() data.Deps { return s.data }})
	t.Cleanup(func() { authz.SetAgents(nil) })
	page := s.create("", "GTM plan")
	file := filepath.Join(s.volume, docs.PagesFolder, page+".doc.json")
	raw, _ := json.Marshal(map[string]any{"format": 1, "doc": prosemirror.FromMarkdown("## Where it stands\n\nTwo campaigns live.\n\n## Still open\n\nPricing.")})
	if err := os.WriteFile(file, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	s.do("docs.keep", page, map[string]any{"name": "Plan keeper", "sections": []string{"Where it stands"}, "instructions": "Keep the status short."})
	d := docstools.Deps{Root: s.root, Records: s.data, Collab: s.collab, Bus: func() *bus.Bus { return s.bus }}
	id, _ := strconv.ParseUint(page, 10, 64)
	agent := features.Principal{Kind: features.PrincipalAgent, TenantID: features.LocalTenantID, AgentID: id}
	until(t, "the keeper's agent is a member of its page", func() bool { return authz.HasRole(s.args().Ctx, agent, docs.RoleMember, page) })
	keeper := func() docstools.Keeper {
		k, _, _ := docstools.ReadKeeper(s.args(), d, page)
		return k
	}

	tool := func(name, args string) chatservice.Message {
		return chatservice.Message{Role: chatservice.RoleAssistant, ToolCalls: []chatservice.ToolCall{{ID: name, Name: strings.ReplaceAll(name, ".", "_"), Args: json.RawMessage(args)}}}
	}
	say := func(text string) chatservice.Message {
		return chatservice.Message{Role: chatservice.RoleAssistant, Content: text}
	}
	s.chat.mu.Lock()
	s.chat.script = []chatservice.Message{
		tool("docs.keeper.describe", `{"page":"`+page+`"}`),
		tool("docs.keeper.write", `{"page":"`+page+`","section":"Where it stands","markdown":"Three campaigns live; the launch is on track."}`),
		say("Suggested a new *Where it stands*: three campaigns live."),
	}
	s.chat.mu.Unlock()

	// On demand: only someone who may change the page asks
	if res := s.tryAs(person(8), "docs.keeper.run", page, map[string]any{}); res.Common.Code < 300 {
		t.Fatal("a stranger ran the keeper")
	}
	s.do("docs.keeper.run", page, map[string]any{})
	until(t, "the keeper's report", func() bool { return strings.Contains(keeper().Report, "three campaigns live") })
	doc, _ := prosemirror.Parse(mustRead(t, file))
	sec, _ := prosemirror.FindSection(doc, "Where it stands")
	if !prosemirror.HasSuggestionsBy(doc.Content[sec.Index+1:sec.End], "agent:"+page) || sec.Text != "Two campaigns live." {
		t.Fatalf("the keeper's suggestion: %s", mustJSON(doc))
	}
	if !strings.Contains(strings.Join(s.chat.systems, "\n"), "You are Plan keeper, a page keeper") {
		t.Errorf("the keeper's prompt: %v", s.chat.systems)
	}

	// A comment naming it: it answers once in the thread
	s.chat.mu.Lock()
	s.chat.script = []chatservice.Message{say("I suggested the launch date; accept it in the page.")}
	s.chat.mu.Unlock()
	s.do("docs.comment.add", "c1", map[string]any{"page": page, "body": "@Plan keeper please add the launch date"})
	until(t, "the keeper's answer", func() bool {
		c := s.comment("keeper-c1")
		return c != nil && c["thread"] == "c1" && strings.Contains(fmt.Sprint(c["body"]), "launch date")
	})
	s.do("docs.comment.add", "c2", map[string]any{"page": page, "body": "Nothing for the keeper here"})
	time.Sleep(time.Second)
	if s.comment("keeper-c2") != nil {
		t.Error("a comment that does not name the keeper woke it")
	}

	// Its hour: due now in its zone, the hour trigger runs it once
	s.chat.mu.Lock()
	s.chat.script = []chatservice.Message{say("Scheduled run: nothing changed.")}
	s.chat.mu.Unlock()
	now := time.Now().UTC()
	s.do("docs.keep", page, map[string]any{"schedule": "daily", "hour": now.Hour(), "zone": "UTC"})
	g := s.graphs["docs-onKeeperHour"]
	app := features.ServiceArgs{Ctx: s.args().Ctx, Principal: features.AppPrincipal(features.LocalTenantID, docs.AppID)}
	s.chat.mu.Lock()
	before := len(s.chat.systems)
	s.chat.mu.Unlock()
	for range 2 {
		if _, err := s.eng.Run(engine.RunArgs{ServiceArgs: app, Graph: &g, Event: "live.onSchedule", Inputs: cognition.Values{"time": now.Format(time.RFC3339)}}); err != nil {
			t.Fatal(err)
		}
	}
	until(t, "the scheduled run's report", func() bool { return strings.Contains(keeper().Report, "Scheduled run") })
	time.Sleep(time.Second)
	s.chat.mu.Lock()
	if n := len(s.chat.systems) - before; n != 1 {
		t.Errorf("the hour ran the keeper %d times", n)
	}
	s.chat.mu.Unlock()
	if res := s.try("docs.keep", page, map[string]any{"zone": "Nowhere/Else"}); res.Common.Code < 300 {
		t.Error("a keeper took a time zone that does not exist")
	}
}

func mustRead(t *testing.T, file string) []byte {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
