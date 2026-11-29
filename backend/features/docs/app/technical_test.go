package docsapp_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/docs"
	docstools "github.com/SgtFlame/foundation/backend/features/docs/tools"
)

// The technical writer (forge 35f-2): a how-to in a technical project is
// checked against its kind and the house style, a round in the 📘 mode
// reads the built-in house style and its own instructions, and offers
// kb.search; a page made from a built-in template has its kind.
func TestTechnicalWriter(t *testing.T) {
	s := newStack(t)
	eng := s.writer()
	manual := s.create("", "Manual")
	howto := s.create(manual, "Rotate Keys")
	s.write(howto, "We will rotate the keys. The user should open settings.")
	s.do("record.update", howto, map[string]any{"entity": docs.EntityPage, "set": map[string]any{"docKind": "howto"}})
	s.do("docs.project.set", "manualProject", map[string]any{"page": manual, "kind": "technical"})
	if docstools.ModeForKind("technical") != "docsTechWriter" {
		t.Fatal("no mode for technical projects")
	}

	workbench := json.RawMessage(`{"focused":"t1","editors":[{"tab":"t1","kind":"app:docsapp:page","subject":{"type":"docsPage","id":"` + howto + `"}}]}`)
	call := func(id, name, args string) chatservice.Message {
		return chatservice.Message{Role: chatservice.RoleAssistant, ToolCalls: []chatservice.ToolCall{{ID: id, Name: name, Args: json.RawMessage(args)}}}
	}
	out, systems := s.runMode(eng, "docsTechWriter", features.LocalPrincipal(), "Check this how-to.", workbench,
		call("c1", "docs_check", `{"page":"`+howto+`"}`),
		chatservice.Message{Role: chatservice.RoleAssistant, Content: "It has no steps yet."})
	if out.Failed != "" || len(out.Calls) != 1 || out.Calls[0].Status != "done" {
		t.Fatalf("the round: failed %q, calls %+v", out.Failed, out.Calls)
	}
	if len(systems) == 0 || !strings.Contains(systems[0], "# Mode: 📘 Technical writer") || !strings.Contains(systems[0], "## Technical writing") ||
		!strings.Contains(systems[0], "Write headings in sentence case") {
		t.Errorf("the prompt lacks the mode or the house style: %v", systems)
	}
	raw := out.Calls[0].Result
	for _, want := range []string{`"kind":"section"`, `"kind":"tense"`, `"kind":"person"`, `"docKind":"howto"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("docs.check lacks %s: %s", want, raw)
		}
	}

	// A page made from the how-to template is a how-to
	made := s.call("fn-docs-createPage", cognition.Values{"volume": volumeID, "template": "builtin:how-to"})
	id, _ := made["id"].(string)
	if s.page(id) == nil {
		t.Fatalf("no page from the template: %v", made)
	}
	page, err := docstools.Read(s.args(), docstools.Deps{Root: s.root, Records: s.data}, id)
	if err != nil || page["docKind"] != "howto" {
		t.Fatalf("the template's page: %v %v", page["docKind"], err)
	}
}
