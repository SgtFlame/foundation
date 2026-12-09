package recordsnodes

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestFollow(t *testing.T) {
	links := map[string][]string{"a": {"b"}, "b": {"c", "d"}, "c": {"a"}, "d": nil}
	next := func(id string) ([]string, bool, error) {
		l, ok := links[id]
		return l, ok, nil
	}
	r, _ := Follow("b", "a", 100, next)
	if !r.Reached || !reflect.DeepEqual(r.Path, []string{"b", "c", "a"}) {
		t.Fatalf("path to a: %+v", r)
	}
	r, _ = Follow("d", "a", 100, next)
	if r.Reached || len(r.Records) != 0 || !r.Complete {
		t.Fatalf("d reaches nothing: %+v", r)
	}
	r, _ = Follow("a", "", 100, next)
	if !reflect.DeepEqual(r.Records, []string{"b", "c", "d", "a"}) {
		t.Fatalf("everything from a, nearest first, a itself through the cycle: %+v", r.Records)
	}
	r, _ = Follow("a", "", 1, next)
	if r.Complete {
		t.Fatalf("max 1 stops early: %+v", r)
	}
}

func TestRelationIDs(t *testing.T) {
	for raw, want := range map[string][]string{`"x"`: {"x"}, `["x","y"]`: {"x", "y"}, `[12345678901234567890]`: {"12345678901234567890"}, `null`: nil, `[{"_id":"z"}]`: {"z"}} {
		if got := RelationIDs(json.RawMessage(raw)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", raw, got, want)
		}
	}
}
