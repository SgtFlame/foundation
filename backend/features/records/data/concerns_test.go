package data_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// Queries with expansions, which run again only for a record that concerns
// their answer, end equal to a fresh read however the records change, and
// tell how far they are (forge 72f-2).
func TestExpandedQueriesMissNoChange(t *testing.T) {
	f := setup(t)
	f.people()
	r := rand.New(rand.NewPCG(seed, 7))
	titles := []string{"a", "b", "c", "d"}
	var mu sync.Mutex
	ids := map[string][]string{}
	pick := func(r *rand.Rand, entity string) string {
		mu.Lock()
		defer mu.Unlock()
		return ids[entity][r.IntN(len(ids[entity]))]
	}
	values := func(r *rand.Rand, entity string) map[string]any {
		if entity == "person" {
			return map[string]any{"name": fmt.Sprint("P", r.IntN(1000))}
		}
		return map[string]any{"title": titles[r.IntN(len(titles))], "owner": pick(r, "person"), "helpers": []string{pick(r, "person")}}
	}
	for _, entity := range []string{"person", "person", "person", "person", "job", "job", "job", "job", "job", "job"} {
		ids[entity] = append(ids[entity], f.ok("record.create", "", map[string]any{"entity": entity, "values": values(r, entity)}).Target)
	}
	f.settle()

	type sub struct {
		q data.Query
		s *findSink
	}
	var subs []sub
	for i := range 30 {
		q := data.Query{Entity: "job", Sort: []data.Sort{{Field: "title"}}, Expand: []string{"owner", "helpers"}[:1+i%2], Limit: []int{0, 3, 1000}[r.IntN(3)]}
		switch i % 3 {
		case 0:
			q.Where = map[string]json.RawMessage{"title": json.RawMessage(fmt.Sprintf("%q", titles[i%len(titles)]))}
		case 1:
			q.Where = map[string]json.RawMessage{"owner": json.RawMessage(fmt.Sprintf("%q", pick(r, "person")))}
		}
		subs = append(subs, sub{q, f.find(q)})
	}
	var wg sync.WaitGroup
	for c := range 3 {
		b, cr := bus.New(f.p), rand.New(rand.NewPCG(seed+uint64(c), 11))
		wg.Go(func() {
			for range 80 {
				entity := []string{"job", "job", "job", "person"}[cr.IntN(4)]
				switch k := cr.IntN(10); {
				case k < 2:
					if res := f.on(b, "record.create", "", map[string]any{"entity": entity, "values": values(cr, entity)}); res.Target != "" {
						mu.Lock()
						ids[entity] = append(ids[entity], res.Target)
						mu.Unlock()
					}
				case k < 4 && entity == "job":
					f.on(b, "record.delete", pick(cr, entity), map[string]any{"entity": entity})
				default:
					f.on(b, "record.update", pick(cr, entity), map[string]any{"entity": entity, "set": values(cr, entity)})
				}
			}
		})
	}
	wg.Wait()
	last := f.ok("record.create", "", map[string]any{"entity": "job", "values": map[string]any{"title": "z"}}).Seq
	f.settle()
	for _, s := range subs {
		f.matches(t, s.s, s.q)
		eventually(t, func() string {
			s.s.mu.Lock()
			defer s.s.mu.Unlock()
			if at := s.s.pos[live.StreamName(features.LocalTenantID, live.AreaRecords)]; at < last {
				return fmt.Sprintf("%+v reached %d of %d", s.q, at, last)
			}
			return ""
		})
	}
}

// What concerns an answer: what it shows and expands, and what matches now.
func TestConcerns(t *testing.T) {
	f := setup(t)
	f.people()
	person := func(name string) string {
		return f.ok("record.create", "", map[string]any{"entity": "person", "values": map[string]any{"name": name}}).Target
	}
	job := func(title, owner string) string {
		return f.ok("record.create", "", map[string]any{"entity": "job", "values": map[string]any{"title": title, "owner": owner}}).Target
	}
	ann, bob := person("Ann"), person("Bob")
	mine, other := job("mine", ann), job("other", bob)
	f.settle()
	q := data.Query{Entity: "job", Where: map[string]json.RawMessage{"title": json.RawMessage(`"mine"`)}, Expand: []string{"owner"}}
	res, err := data.Find(args(), *f.deps, q)
	if err != nil || len(res.Records) != 1 {
		t.Fatal(len(res.Records), err)
	}
	entry := func(entity, id, title string) *live.Entry {
		return &live.Entry{Key: data.Key(entity, id), Value: live.Projected{Value: json.RawMessage(fmt.Sprintf(`{"title":%q}`, title))}}
	}
	gone := entry("job", other, "")
	gone.Deleted = true
	for _, c := range []struct {
		what string
		e    *live.Entry
		want bool
	}{
		{"one it shows, no longer matching", entry("job", mine, "other"), true},
		{"one it expands", entry("person", ann, ""), true},
		{"one that matches now", entry("job", other, "mine"), true},
		{"one that never matched", entry("job", other, "another"), false},
		{"one that never matched, deleted", gone, false},
		{"one it does not expand", entry("person", bob, ""), false},
	} {
		if got := res.Concerns(c.e); got != c.want {
			t.Errorf("%s: %v, not %v", c.what, got, c.want)
		}
	}
	// A page with more after it does not know what they are
	q.Where, q.Limit = nil, 1
	if res, err = data.Find(args(), *f.deps, q); err != nil || res.Next == "" {
		t.Fatal(res.Next, err)
	}
	if !res.Concerns(entry("job", "elsewhere", "x")) {
		t.Error("a page cut short is concerned by its whole type")
	}
}
