package workflows

import (
	"strings"
	"testing"
)

func TestTemplates(t *testing.T) {
	known := map[string]Step{}
	for _, s := range append(append([]Step{}, Triggers...), Builtins...) {
		known[s.ID] = s
	}
	ids := map[string]bool{}
	for _, tp := range Templates {
		if tp.ID == "" || ids[tp.ID] {
			t.Fatalf("template id %q empty or twice", tp.ID)
		}
		ids[tp.ID] = true
		if tp.Title == "" || tp.Description == "" || len(tp.Apps) == 0 {
			t.Errorf("%s: needs a title, description and apps", tp.ID)
		}
		if !strings.HasPrefix(tp.Trigger.Action, "trigger.") || known[tp.Trigger.Action].ID == "" {
			t.Errorf("%s: trigger %q is not a trigger", tp.ID, tp.Trigger.Action)
		}
		if len(tp.Trigger.Sample) != 1 || len(tp.Trigger.Sample[0]) == 0 {
			t.Errorf("%s: the trigger needs a sample item", tp.ID)
		}
		item := tp.Trigger.Sample[0][0]
		names := map[string]map[string]any{tp.Trigger.Name: tp.Trigger.Params}
		prev := tp.Trigger.Action
		for _, s := range tp.Steps {
			if names[s.Name] != nil {
				t.Errorf("%s: step name %q twice", tp.ID, s.Name)
			}
			names[s.Name] = s.Params
			if strings.HasPrefix(s.Action, "trigger.") {
				t.Errorf("%s: %s is a trigger", tp.ID, s.Name)
			} else if app, name, ok := strings.Cut(s.Action, "."); known[s.Action].ID == "" && (!ok || app == "" || name == "") {
				t.Errorf("%s: %s's action %q is neither built in nor a tool", tp.ID, s.Name, s.Action)
			}
			if p, ok := known[prev]; ok && (s.Output < 0 || s.Output >= len(p.Outputs)) {
				t.Errorf("%s: %s follows output %d, which %s has not", tp.ID, s.Name, s.Output, prev)
			}
			prev = s.Action
			if _, problems := Expand(s.Params, Context{JSON: item, Trigger: item}); len(problems) > 0 {
				t.Errorf("%s: %s: %v", tp.ID, s.Name, problems)
			}
		}
		for _, f := range tp.Fill {
			step, field, _ := strings.Cut(f, ": ")
			p, ok := names[step]
			if !ok {
				t.Errorf("%s: fill %q names no step", tp.ID, f)
			} else if v, ok := p[field]; !ok || v != "" {
				t.Errorf("%s: fill %q should be an empty setting", tp.ID, f)
			}
		}
	}
	if len(TemplateList()) != len(Templates) {
		t.Fatal("TemplateList lost templates")
	}
}
