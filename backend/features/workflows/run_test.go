package workflows

import (
	"testing"
)

func TestRunBuiltins(t *testing.T) {
	items := []any{map[string]any{"n": 1.0, "name": "Ann"}, map[string]any{"n": 5.0, "name": "Bo"}}
	node := func(action string, params map[string]any) Node {
		return Node{ID: "s", Name: "S", Kind: "step", Action: action, Params: params}
	}
	run := func(n Node) Outcome { return RunBuiltin(n.Action, Prepare(n, items, Context{})) }

	o := run(node(StepSet, map[string]any{"fields": map[string]any{"big": "{{ $json.n > 2 }}"}}))
	if len(o.Outputs) != 1 || o.Outputs[0][1].(map[string]any)["big"] != true || o.Outputs[0][1].(map[string]any)["name"] != "Bo" {
		t.Fatalf("set: %+v", o)
	}
	o = run(node(StepSet, map[string]any{"fields": map[string]any{"x": 1.0}, "keepOnly": true}))
	if _, ok := o.Outputs[0][0].(map[string]any)["name"]; ok {
		t.Fatalf("keepOnly kept name: %+v", o)
	}
	o = run(node(StepFilter, map[string]any{"keep": "{{ $json.n > 2 }}"}))
	if len(o.Outputs[0]) != 1 {
		t.Fatalf("filter: %+v", o)
	}
	o = run(node(StepIf, map[string]any{"condition": "{{ $json.name == \"Ann\" }}"}))
	if len(o.Outputs) != 2 || len(o.Outputs[0]) != 1 || len(o.Outputs[1]) != 1 {
		t.Fatalf("if: %+v", o)
	}
	o = run(node(StepDelay, map[string]any{"minutes": 5.0}))
	if o.DelayMinutes != 5 || len(o.Outputs[0]) != 2 || o.Failed != "" {
		t.Fatalf("delay: %+v", o)
	}
	if o = run(node(StepDelay, map[string]any{"minutes": 0.0})); o.Failed == "" {
		t.Fatal("delay of 0 should fail")
	}
	if o = run(node(StepStop, map[string]any{"message": "no {{ $json.name }}"})); o.Failed != "no Ann" {
		t.Fatalf("stop: %+v", o)
	}
	if o = run(node(StepSet, map[string]any{"fields": map[string]any{"x": "{{ nope( }}"}})); o.Failed == "" {
		t.Fatal("a broken expression should fail the step")
	}
	trig := Node{ID: "t", Kind: "trigger", Action: TriggerManual}
	if o = RunBuiltin(TriggerManual, Prepare(trig, items, Context{})); len(o.Outputs[0]) != 2 {
		t.Fatalf("trigger: %+v", o)
	}
}

func TestFollowing(t *testing.T) {
	s := Snapshot{Connections: []Connection{{From: "a", Output: 0, To: "b"}, {From: "a", Output: 1, To: "c"}, {From: "b", To: "d"}}}
	outs := [][]any{{map[string]any{}}, {}}
	next := Following(s, "9", "9-x", "a", outs)
	if len(next) != 1 || next[0].Node != "b" {
		t.Fatalf("next: %+v", next)
	}
	again := Following(s, "9", "9-x", "a", outs)
	if again[0].ID != next[0].ID {
		t.Fatal("ids must be the same each time")
	}
	if other := Following(s, "9", "9-y", "a", outs); other[0].ID == next[0].ID {
		t.Fatal("ids must differ by the step leading there")
	}
}

func TestOutputs(t *testing.T) {
	steps := []any{
		map[string]any{"name": "Find", "finishedAt": "2026-01-01T00:00:00Z", "output": []any{[]any{map[string]any{"id": "old"}}}},
		map[string]any{"name": "Find", "finishedAt": "2026-01-02T00:00:00Z", "output": []any{[]any{map[string]any{"id": "new"}}, []any{map[string]any{"id": "2"}}}},
	}
	o := Outputs(steps)["Find"].(map[string]any)
	if o["json"].(map[string]any)["id"] != "new" || len(o["items"].([]any)) != 2 {
		t.Fatalf("outputs: %+v", o)
	}
	v, problems := Expand("{{ $node[\"Find\"].json.id }}", Context{Nodes: Outputs(steps)})
	if v != "new" || len(problems) > 0 {
		t.Fatalf("expand: %v %v", v, problems)
	}
}
