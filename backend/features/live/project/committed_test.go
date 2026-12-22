package project

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
)

// A read right after this process committed waits for what it committed,
// and for nothing else.
func TestReadsSeeTheLastCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	js := natsd.StartTest(t).JS()
	kv, err := js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "PRJ_1_test"})
	if err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	live.Projectors.Register(reg, live.Projector{Descriptor: extensions.Descriptor{ID: "test"}, Area: live.AreaRecords, Types: []string{"task"}})
	p := &Projections{js: js, reg: reg, buckets: map[string]jetstream.KeyValue{"PRJ_1_test": kv}, ctx: ctx, cancel: cancel}
	write := func(key string, seq uint64) {
		raw, _ := json.Marshal(live.Projected{Stream: "S", Seq: seq, Value: json.RawMessage(`{}`)})
		if _, err := kv.Put(ctx, key, raw); err != nil {
			t.Error(err)
		}
	}
	// read is the sequence of task.a a watch starts with, and how long it took
	read := func(pattern string) (seq uint64, took time.Duration) {
		t.Helper()
		began := time.Now()
		ch, err := p.Watch(ctx, 1, "test", pattern)
		if err != nil {
			t.Fatal(err)
		}
		for e := range ch {
			if e == nil {
				return seq, time.Since(began)
			}
			if e.Key == "task.a" {
				seq = e.Value.Seq
			}
		}
		t.Fatal("the watch ended")
		return
	}
	target := func(typ, id string) live.Target { return live.Target{Area: live.AreaRecords, Type: typ, ID: id} }

	write("task.a", 1)
	for i, pattern := range []string{"task.a", "task.*"} {
		seq := uint64(10 * (i + 1))
		p.Committed(1, target("task", "a"), seq)
		time.AfterFunc(200*time.Millisecond, func() { write("task.a", seq) })
		if got, took := read(pattern); got != seq || took > time.Second {
			t.Errorf("%s: read at %d after %s, want %d", pattern, got, took, seq)
		}
	}
	p.Committed(1, target("task", "a"), 21)
	time.AfterFunc(200*time.Millisecond, func() { write("task.a", 21) })
	if v, ok, err := p.Get(ctx, 1, "test", "task.a"); err != nil || !ok || v.Seq != 21 {
		t.Errorf("got %d %v %v, want 21", v.Seq, ok, err)
	}
	// Another tenant's, another area's, a type it does not fold, another key
	p.Committed(2, target("task", "a"), 99)
	p.Committed(1, live.Target{Area: live.AreaDefinitions, Type: "task", ID: "a"}, 99)
	p.Committed(1, target("note", "a"), 99)
	p.Committed(1, target("task", "b"), 99)
	if got, took := read("task.a"); got != 21 || took > time.Second {
		t.Errorf("read at %d after %s, want 21 at once", got, took)
	}
	// One never folded holds a read up only while it is recent
	p.Committed(1, target("task", "a"), 100)
	if got, took := read("task.a"); got != 21 || took < time.Second || took > 2*recentFor {
		t.Errorf("read at %d after %s, want 21 after about %s", got, took, recentFor)
	}
	if got, took := read("task.a"); got != 21 || took > time.Second {
		t.Errorf("read at %d after %s, want 21 at once: the commit is long ago", got, took)
	}
}
