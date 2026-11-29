package docsapp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/docs"
	docstools "github.com/SgtFlame/foundation/backend/features/docs/tools"
)

// project reads the project query once as the local user.
func (s *stack) project(page string) (string, map[string]any, bool) {
	s.t.Helper()
	raw, _ := json.Marshal(map[string]any{"page": page})
	v, _, failed := s.subs.Once(s.args(), "docs.project", raw)
	if failed != nil {
		s.t.Fatalf("project: %s", failed.Message)
	}
	b, _ := json.Marshal(v)
	type res struct {
		Access  string         `json:"access"`
		Project map[string]any `json:"project"`
		Own     bool           `json:"own"`
	}
	var out struct {
		res
		Result *res `json:"result"`
	}
	_ = json.Unmarshal(b, &out)
	if out.Result != nil {
		return out.Result.Access, out.Result.Project, out.Result.Own
	}
	return out.Access, out.Project, out.Own
}

func (s *stack) write(page, paragraph string) {
	s.t.Helper()
	doc, _ := json.Marshal(map[string]any{"format": 1, "doc": map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": paragraph}}}}}})
	if err := os.WriteFile(filepath.Join(s.volume, docs.PagesFolder, page+".doc.json"), doc, 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// A writing project (forge 35f-1): a page and its subpages with a style
// profile, a glossary and a reference subpage; a round in the writer mode
// template about a page in it reads the profile and the reference first,
// checks the page and comments on a quote; a reference outside the project
// is refused; removing the project leaves its pages to the general Writer.
func TestWritingProject(t *testing.T) {
	s := newStack(t)
	eng := s.writer()
	novel := s.create("", "Novel")
	bible := s.create(novel, "Bible")
	characters := s.create(bible, "Characters")
	s.write(characters, "Aria is a dragon rider from the northern isles.")
	chapter := s.create(novel, "Chapter 1")
	s.write(chapter, "Arya flew over the hills. Arya flew again at dawn.")
	other := s.create("", "Elsewhere")

	s.do("docs.project.set", "novelProject", map[string]any{"page": novel, "kind": "fantasy", "voice": "lyrical and spare", "draft": false,
		"glossary": []any{map[string]any{"term": "Aria", "avoid": []any{"Arya"}}}, "reference": bible})
	if res := s.try("docs.project.set", "badProject", map[string]any{"page": chapter, "reference": other}); res.Common.Code < 300 {
		t.Errorf("a reference outside the project was taken")
	}
	if res := s.try("docs.project.set", "kindless", map[string]any{"page": other, "kind": "cookbook"}); res.Common.Code < 300 {
		t.Errorf("an unknown kind was taken")
	}

	access, p, own := s.project(chapter)
	if access != "write" || p == nil || p["kind"] != "fantasy" || own {
		t.Fatalf("the chapter's project: %q %v %v", access, p, own)
	}
	if _, p, own := s.project(novel); p == nil || !own {
		t.Errorf("the novel's own project: %v %v", p, own)
	}
	if _, p, _ := s.project(other); p != nil {
		t.Errorf("a page outside it has a project: %v", p)
	}
	// Only the fields given change
	s.do("docs.project.set", "novelProject", map[string]any{"tense": "past"})
	if _, p, _ := s.project(chapter); p["voice"] != "lyrical and spare" || p["tense"] != "past" {
		t.Errorf("after a change: %v", p)
	}

	project, refs, ok, err := s.deps().WritingContext(s.args(), chapter)
	if err != nil || !ok || project.Kind != "fantasy" || len(refs) != 2 || refs[0].Title != "Bible" || !strings.Contains(refs[1].Markdown, "dragon rider") {
		t.Fatalf("the writing context: %v %v %+v %+v", ok, err, project, refs)
	}

	workbench := json.RawMessage(`{"focused":"t1","editors":[{"tab":"t1","kind":"app:docsapp:page","subject":{"type":"docsPage","id":"` + chapter + `"}}]}`)
	call := func(id, name, args string) chatservice.Message {
		return chatservice.Message{Role: chatservice.RoleAssistant, ToolCalls: []chatservice.ToolCall{{ID: id, Name: name, Args: json.RawMessage(args)}}}
	}
	out, systems := s.runMode(eng, docstools.TemplateID, features.LocalPrincipal(), "Check this chapter.", workbench,
		call("c1", "docs_check", `{"page":"`+chapter+`"}`),
		call("c2", "docs_comment", `{"page":"`+chapter+`","quote":"Arya","body":"The bible spells her **Aria**."}`),
		chatservice.Message{Role: chatservice.RoleAssistant, Content: "I left a comment on the name."})
	if out.Failed != "" || len(out.Calls) != 2 || out.Calls[0].Status != "done" || out.Calls[1].Status != "done" {
		t.Fatalf("the round: failed %q, calls %+v", out.Failed, out.Calls)
	}
	if len(systems) == 0 || !strings.Contains(systems[0], "lyrical and spare") || !strings.Contains(systems[0], "dragon rider") || !strings.Contains(systems[0], "do not draft new prose") {
		t.Errorf("the prompt lacks the project: %v", systems)
	}
	var check map[string]any
	_ = json.Unmarshal([]byte(out.Calls[0].Result), &check)
	if raw, _ := json.Marshal(check); !strings.Contains(string(raw), `"kind":"glossary"`) || !strings.Contains(string(raw), `"kind":"repetition"`) {
		t.Errorf("docs.check found no glossary or repetition finding: %s", raw)
	}
	if _, list := s.comments(owner, chapter); len(list) != 1 || list[0]["quote"] != "Arya" {
		t.Errorf("the comment: %v", list)
	}

	s.do("docs.project.remove", "novelProject", map[string]any{})
	if _, _, ok, _ := s.deps().WritingContext(s.args(), chapter); ok {
		t.Errorf("the project is still there")
	}
}
