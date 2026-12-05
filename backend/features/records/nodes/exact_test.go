package recordsnodes

import "testing"

// Forge 26k-1: a trigger's record keeps a user id past 2^53 exact, so
// string(record._createdBy) names the person who made it.
func TestExactRecord(t *testing.T) {
	rec, err := exactRecord([]byte(`{"_createdBy": 122496367720951493, "seen": 4, "nested": {"by": 122496367720951493}, "list": [122496367720951493, 1.5]}`))
	if err != nil {
		t.Fatal(err)
	}
	if rec["_createdBy"] != "122496367720951493" || rec["seen"] != float64(4) {
		t.Fatalf("top level: %#v", rec)
	}
	if rec["nested"].(map[string]any)["by"] != "122496367720951493" {
		t.Fatalf("nested: %#v", rec["nested"])
	}
	if l := rec["list"].([]any); l[0] != "122496367720951493" || l[1] != 1.5 {
		t.Fatalf("list: %#v", l)
	}
}
