package ops

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestGroupMatchesAdd checks that grouping a log at once gives what adding
// its entries one at a time does: the requests newest first, their ops and
// summaries (forge 170k-6).
func TestGroupMatchesAdd(t *testing.T) {
	var entries []Entry
	reqs := []string{"a", "b", "a", "c", "b", "b", "d", "a", "c"}
	for i, r := range reqs {
		entries = append(entries, Entry{Seq: uint64(i + 1), Command: "prefab.setInfo", TargetType: "prefab", Target: "p" + r, Request: r, Principal: 7, Time: time.Unix(int64(i), 0).UTC()})
	}
	title := func(c string) string { return strings.ToUpper(c) }
	want := Log{Requests: []Request{}}
	for _, e := range entries {
		want, _ = add(want, e, title)
	}
	got := group(append([]Entry(nil), entries...), title)
	if !reflect.DeepEqual(got, want) {
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		t.Fatalf("group gave\n%s\nadding gave\n%s", a, b)
	}
	if empty := group(nil, nil); empty.Requests == nil {
		t.Fatal("an empty log has no requests list")
	}
}

// TestGroupLargeRequest: a tenant seeded with thousands of ops in one
// request lists its undo stack at once, not after minutes (forge 170k-6:
// the Lesson editor's undo never loaded).
func TestGroupLargeRequest(t *testing.T) {
	args := json.RawMessage(fmt.Sprintf(`{"text":%q}`, strings.Repeat("x", 2000)))
	var entries []Entry
	for i := range 4000 {
		entries = append(entries, Entry{Seq: uint64(i + 1), Command: "prefab.import", TargetType: "prefab", Target: fmt.Sprint("p", i), Args: args, Request: "seed", Principal: 1})
	}
	start := time.Now()
	rs := Requests(entries)
	if len(rs) != 1 || len(rs[0].Ops) != 4000 {
		t.Fatalf("got %d requests", len(rs))
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("grouping 4000 ops took %s", d)
	}
}
