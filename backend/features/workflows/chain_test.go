package workflows

import (
	"encoding/json"
	"testing"
)

func TestChain(t *testing.T) {
	var nodes, conns []any
	_ = json.Unmarshal([]byte(`[
	 {"_id":"w-t","name":"","kind":"trigger","action":"trigger.form","sample":{"answers":{"email":"ana@example.com"},"form":"f1"}},
	 {"_id":"w-a","name":"Check","action":"wf.if"},
	 {"_id":"w-b","name":"Add contact","action":"crm.createContact","sample":[{"id":"c1","name":"Ana"}]},
	 {"_id":"w-c","name":"Tell me","action":"nexus.post"},
	 {"_id":"w-z","name":"Loose","action":"wf.noop"}]`), &nodes)
	_ = json.Unmarshal([]byte(`[
	 {"from":"w-t","output":0,"to":"w-a"},
	 {"from":"w-a","output":1,"to":"w-c"},
	 {"from":"w-a","output":0,"to":"w-b"}]`), &conns)
	rows := Chain(nodes, conns)
	var order []string
	for _, r := range rows {
		order = append(order, r.ID)
	}
	if got, want := order, []string{"w-t", "w-a", "w-b", "w-c", "w-z"}; !equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	if r := rows[2]; r.Depth != 1 || r.After != "w-a" || r.Output != 0 || r.Branch != "true" || r.Number != 2 {
		t.Errorf("true branch row: %+v", r)
	}
	if r := rows[3]; r.Depth != 1 || r.Branch != "false" || r.Output != 1 {
		t.Errorf("false branch row: %+v", r)
	}
	if !rows[4].Unreached || rows[4].After != "" {
		t.Errorf("unreached row: %+v", rows[4])
	}
	if got := rows[1].Outputs; !equal(got, []string{"true", "false"}) {
		t.Errorf("if outputs %v", got)
	}
	paths := map[string]any{}
	for _, v := range rows[3].Variables {
		paths[v.Path] = v.Sample
	}
	for _, p := range []string{"$json", "$trigger.answers.email", `$node["Check"].json`, "$now"} {
		if _, ok := paths[p]; !ok {
			t.Errorf("Tell me lacks %s: %v", p, paths)
		}
	}
	if paths["$trigger.answers.email"] != "ana@example.com" {
		t.Errorf("sample %v", paths["$trigger.answers.email"])
	}
	if _, ok := paths[`$node["Add contact"].json.name`]; ok {
		t.Error("a step on the other branch is offered")
	}
	// the trigger offers only the clock
	if len(rows[0].Variables) != 2 {
		t.Errorf("trigger variables %+v", rows[0].Variables)
	}
	if accessor("first name") != `["first name"]` || accessor("email") != ".email" {
		t.Error("accessor")
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
