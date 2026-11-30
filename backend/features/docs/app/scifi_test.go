package docsapp_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/docs"
	docstools "github.com/SgtFlame/foundation/backend/features/docs/tools"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	toolsnodes "github.com/SgtFlame/foundation/backend/features/tools/nodes"
)

// The sci-fi writer (forge 35f-4): a sci-fi project's chapter runs the
// sci-fi checks; Physics and distances has the model only extract the
// journey and works its time out itself, commenting with light's time to
// Proxima; a hard project also holds a silent book to light's speed; the
// 🚀 mode's prompt has its instructions.
func TestSciFiWriter(t *testing.T) {
	s := newStack(t)
	s.retrieval = &bible{}
	book := s.create("", "The Long Dark")
	chapter := s.create(book, "Chapter One")
	s.page(chapter)
	s.write(chapter, "A week later they docked at Proxima, the jump drive cold. Mars answered at once.")
	s.do("docs.project.set", "darkProject", map[string]any{"page": book, "kind": "scifi"})
	if docstools.ModeForKind("scifi") != "docsSciFiWriter" {
		t.Fatal("no mode for sci-fi projects")
	}
	ids := docstools.CheckIDs(docs.Project{Kind: "scifi"})
	if len(ids) != 7 || ids[len(ids)-1] != "docsCheckPhysics" || strings.Contains(strings.Join(ids, ","), "docsCheckMagic") {
		t.Fatalf("the sci-fi checks: %v", ids)
	}

	chat := &scriptedChat{}
	toolsnodes.Contribute(s.reg, func() toolsnodes.Deps { return toolsnodes.Deps{Calls: noCalls{}, Chat: chat, Registry: s.reg} })
	none := chatservice.Message{Role: chatservice.RoleAssistant, Content: `{"findings":[]}`}
	claims := func() chatservice.Message {
		raw, _ := json.Marshal(map[string]any{"claims": []any{
			map[string]any{"kind": "journey", "quote": "A week later they docked at Proxima", "from": "Sun", "to": "Proxima Centauri", "days": 7, "fasterThanLight": "no"},
			map[string]any{"kind": "message", "quote": "Mars answered at once", "distance": 1.5, "unit": "au", "days": 0, "fasterThanLight": "unknown"},
		}})
		return chatservice.Message{Role: chatservice.RoleAssistant, Content: string(raw)}
	}
	chat.script = []chatservice.Message{none, none, none, none, none, none, claims()}
	out := s.call("fn-docs-checkContinuity", cognition.Values{"page": chapter})
	if len(chat.systems) != 7 || !strings.Contains(chat.systems[6], "never judge or compute") {
		t.Fatalf("the checks' prompts: %d %v", len(chat.systems), out)
	}
	if fmt.Sprint(out["comments"]) != "1" {
		t.Fatalf("soft: %v", out)
	}
	findings, _ := out["findings"].([]any)
	m := findings[0].(map[string]any)
	r, _, err := data.Get(s.args(), s.data, "docsComment", fmt.Sprint(m["comment"]))
	if err != nil || r == nil {
		t.Fatalf("the comment: %v", err)
	}
	var body string
	_ = json.Unmarshal(r["body"], &body)
	if !strings.Contains(body, "Continuity (Physics and distances)") || !strings.Contains(body, "4.2 years at light's speed") {
		t.Fatalf("the comment's body: %s", body)
	}

	// Hard: the book says nothing of faster-than-light messages, so Mars
	// cannot answer at once
	s.do("docs.project.set", "darkProject", map[string]any{"hardness": "hard", "checks": []string{"docsCheckPhysics"}})
	chat.systems, chat.script = nil, []chatservice.Message{claims()}
	out = s.call("fn-docs-checkContinuity", cognition.Values{"page": chapter})
	if fmt.Sprint(out["comments"]) != "2" || !strings.Contains(fmt.Sprint(out["findings"]), "minutes each way") {
		t.Fatalf("hard: %v", out)
	}

	// The 🚀 mode reads its own instructions
	eng := s.writer()
	workbench := json.RawMessage(`{"focused":"t1","editors":[{"tab":"t1","kind":"app:docsapp:page","subject":{"type":"docsPage","id":"` + chapter + `"}}]}`)
	_, systems := s.runMode(eng, "docsSciFiWriter", features.LocalPrincipal(), "Is this plausible?", workbench,
		chatservice.Message{Role: chatservice.RoleAssistant, Content: "Let me work it out."})
	if len(systems) == 0 || !strings.Contains(systems[0], "# Mode: 🚀 Sci-fi writer") || !strings.Contains(systems[0], "science.travelTime") {
		t.Fatalf("the prompt lacks the mode: %v", systems)
	}
}
