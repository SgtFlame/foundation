package docsapp_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/docs"
	docstools "github.com/SgtFlame/foundation/backend/features/docs/tools"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// The poetry writer (forge 35f-5): a poetry project's pages take a poem
// form, the prosody tools check one without a model, and the 🪶 mode's
// prompt has its instructions.
func TestPoetryWriter(t *testing.T) {
	s := newStack(t)
	book := s.create("", "Small Poems")
	poem := s.create(book, "An Old Pond")
	s.do("docs.project.set", "poemsProject", map[string]any{"page": book, "kind": "poetry"})
	if docstools.ModeForKind("poetry") != "docsPoetryWriter" {
		t.Fatal("no mode for poetry projects")
	}
	s.do("record.update", poem, map[string]any{"entity": docs.EntityPage, "set": map[string]any{"poemForm": "haiku"}})
	if p := s.page(poem); p["poemForm"] != "haiku" {
		t.Fatalf("the poem's form: %v", p["poemForm"])
	}

	run := func(id string, args any) map[string]any {
		t.Helper()
		for _, tool := range tools.Tools.All(s.reg) {
			if tool.ID == id {
				raw, _ := json.Marshal(args)
				res, err := tool.Run(tools.Call{ServiceArgs: s.args(), Name: id, Args: raw})
				if err != nil {
					t.Fatalf("%s: %v", id, err)
				}
				return res.Content
			}
		}
		t.Fatalf("no tool %s", id)
		return nil
	}
	// A line of placeholder text, three syllables short of a haiku's
	out := run(docstools.CheckFormID, map[string]any{"form": "haiku", "poem": "the green leaves are wet\nrain\nthe garden is still and calm"})
	if !strings.Contains(strings.ToLower(jsonOf(out["departures"])), "line 2") {
		t.Fatalf("the haiku's departures: %s", jsonOf(out))
	}
	if words := jsonOf(run(docstools.RhymesID, map[string]any{"word": "day"})["words"]); !strings.Contains(words, "way") {
		t.Fatalf("rhymes for day: %s", words)
	}

	eng := s.writer()
	workbench := json.RawMessage(`{"focused":"t1","editors":[{"tab":"t1","kind":"app:docsapp:page","subject":{"type":"docsPage","id":"` + poem + `"}}]}`)
	_, systems := s.runMode(eng, "docsPoetryWriter", features.LocalPrincipal(), "Scan this poem", workbench,
		chatservice.Message{Role: chatservice.RoleAssistant, Content: "Scanning it."})
	if len(systems) == 0 || !strings.Contains(systems[0], "# Mode: 🪶 Poetry writer") || !strings.Contains(systems[0], "prosody.scan") {
		t.Fatalf("the prompt lacks the mode: %v", systems)
	}
}

func jsonOf(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
