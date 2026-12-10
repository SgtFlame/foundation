package workflows

import (
	"reflect"
	"testing"
	"time"
)

func TestExpand(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC)
	c := Context{
		JSON:    map[string]any{"name": "Ann Example", "email": "ann@example.com", "lines": []any{map[string]any{"sku": "a"}, map[string]any{"sku": "b"}}, "n": 3.0},
		Trigger: map[string]any{"form": "contact"},
		Nodes:   map[string]any{"Create contact": map[string]any{"json": map[string]any{"id": "c1"}}},
		Vars:    map[string]any{"team": "sales"},
		Now:     now,
	}
	params := map[string]any{
		"title":   "Call {{ firstName($json.name) }} ({{ $json.email }})",
		"contact": `{{ $node["Create contact"].json.id }}`,
		"count":   "{{ $json.n + 1 }}",
		"skus":    `{{ pluck($json.lines, "sku") }}`,
		"due":     "{{ addDays($today, 2) }}",
		"when":    `{{ formatDate($now, "dddd D MMMM YYYY") }}`,
		"team":    "{{ $vars.team }}",
		"form":    "{{ $trigger.form }}",
		"plain":   "no braces",
		"nested":  []any{map[string]any{"x": "{{ slug($json.name) }}"}, 7.0},
		"phone":   `{{ default($json.phone, "none") }}`,
	}
	got, problems := Expand(params, c)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	want := map[string]any{
		"title": "Call Ann (ann@example.com)", "contact": "c1", "count": 4.0, "skus": []any{"a", "b"},
		"due": "2026-12-16", "when": "Monday 14 December 2026", "team": "sales", "form": "contact", "plain": "no braces",
		"nested": []any{map[string]any{"x": "ann-example"}, 7.0}, "phone": "none",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func TestExpandProblems(t *testing.T) {
	got, problems := Expand(map[string]any{"a": "{{ 1 + }}", "b": map[string]any{"c": "x {{ nope( }} y"}}, Context{})
	if len(problems) != 2 {
		t.Fatalf("problems %v", problems)
	}
	paths := map[string]bool{problems[0].Path: true, problems[1].Path: true}
	if !paths["a"] || !paths["b.c"] {
		t.Fatalf("paths %v", problems)
	}
	if got.(map[string]any)["a"] != "{{ 1 + }}" {
		t.Fatalf("a failed expression keeps its text: %v", got)
	}
}
