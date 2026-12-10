package workflows

import (
	"encoding/json"
	"testing"
)

func TestTestInput(t *testing.T) {
	var nodes, conns []any
	_ = json.Unmarshal([]byte(`[
	 {"_id":"w-t","kind":"trigger","action":"trigger.manual","params":{"sample":{"email":"ana@example.com"}}},
	 {"_id":"w-a","name":"Check","action":"wf.if","params":{"condition":"{{ $json.email != '' }}"}},
	 {"_id":"w-b","name":"Tidy","action":"wf.set"},
	 {"_id":"w-c","name":"Loose","action":"wf.noop"}]`), &nodes)
	_ = json.Unmarshal([]byte(`[{"from":"w-t","output":0,"to":"w-a"},{"from":"w-a","output":0,"to":"w-b"}]`), &conns)

	tc := TestInput(nodes, conns, "w-t")
	if tc.Problem != "" || len(tc.Items) != 1 || tc.Items[0].(map[string]any)["email"] != "ana@example.com" {
		t.Fatalf("trigger: %+v", tc)
	}
	if tc = TestInput(nodes, conns, "w-a"); tc.Problem != "" || len(tc.Items) != 1 || len(tc.Snapshot.Nodes) != 4 {
		t.Fatalf("after the trigger: %+v", tc)
	}
	if tc = TestInput(nodes, conns, "w-b"); tc.Problem == "" {
		t.Fatalf("untested IF: %+v", tc)
	}
	if tc = TestInput(nodes, conns, "w-c"); tc.Problem == "" {
		t.Fatalf("unreached: %+v", tc)
	}
	// IF tested: its true items go on, and $node holds it
	nodes[1].(map[string]any)["sample"] = []any{[]any{map[string]any{"email": "ana@example.com"}}, []any{}}
	tc = TestInput(nodes, conns, "w-b")
	if tc.Problem != "" || len(tc.Items) != 1 || len(tc.Steps) != 1 || tc.Steps[0].(map[string]any)["name"] != "Check" {
		t.Fatalf("after IF: %+v", tc)
	}
	if got := Outputs(tc.Steps)["Check"].(map[string]any)["json"].(map[string]any)["email"]; got != "ana@example.com" {
		t.Errorf("$node.Check: %v", got)
	}
}
