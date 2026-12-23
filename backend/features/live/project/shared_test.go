package project

import (
	"container/list"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
)

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		pattern, key string
		want         bool
	}{
		{"a.b", "a.b", true}, {"a.b", "a.c", false}, {"a.b", "a", false}, {"a", "a.b", false},
		{"a.*", "a.b", true}, {"a.*", "a.b.c", false}, {"*.b", "a.b", true},
		{"a.>", "a.b.c", true}, {"a.>", "a", false}, {">", "a", true},
	} {
		if got := matches(strings.Split(c.pattern, "."), strings.Split(c.key, ".")); got != c.want {
			t.Errorf("%s matches %s: %v", c.pattern, c.key, got)
		}
	}
}

// Hundreds follow a projection on one consumer, and each gets the keys as
// they were, the end of them, and every change after, once.
func TestWatchesAreShared(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	js := natsd.StartTest(t).JS()
	kv, err := js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "PRJ_1_test"})
	if err != nil {
		t.Fatal(err)
	}
	mine, end := context.WithCancel(ctx)
	p := &Projections{js: js, reg: extensions.NewRegistry(), buckets: map[string]jetstream.KeyValue{"PRJ_1_test": kv}, ctx: mine, cancel: end}
	seq := uint64(0)
	put := func(key string) {
		t.Helper()
		seq++
		raw, _ := json.Marshal(live.Projected{Stream: "S", Seq: seq, Value: json.RawMessage(fmt.Sprintf(`{"n":%d}`, seq))})
		if _, err := kv.Put(ctx, key, raw); err != nil {
			t.Fatal(err)
		}
	}
	take := func(ch <-chan *live.Entry) string {
		t.Helper()
		select {
		case e, ok := <-ch:
			switch {
			case !ok:
				return "end"
			case e == nil:
				return "that is all"
			case e.Deleted:
				return fmt.Sprintf("%s deleted (%v)", e.Key, e.Initial)
			}
			return fmt.Sprintf("%s@%d (%v)", e.Key, e.Value.Seq, e.Initial)
		case <-time.After(5 * time.Second):
			return "nothing"
		}
	}
	expect := func(what string, ch <-chan *live.Entry, want ...string) {
		t.Helper()
		for _, w := range want {
			if got := take(ch); got != w {
				t.Fatalf("%s: %s, want %s", what, got, w)
			}
		}
	}
	consumers := func() int {
		t.Helper()
		s, err := js.Stream(ctx, "KV_PRJ_1_test")
		if err != nil {
			t.Fatal(err)
		}
		return s.CachedInfo().State.Consumers
	}

	put("task.a")
	put("task.b")
	put("note.a")
	put("task.gone")
	if err := kv.Delete(ctx, "task.gone"); err != nil {
		t.Fatal(err)
	}
	var all []<-chan *live.Entry
	for range 200 {
		one, err := p.Watch(ctx, 1, "test", "task.a")
		if err != nil {
			t.Fatal(err)
		}
		many, err := p.Updates(ctx, 1, "test", "task.*")
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, one, many)
	}
	listed, _ := p.Watch(ctx, 1, "test", "task.*")
	gone, _ := p.Watch(ctx, 1, "test", "task.gone")
	never, _ := p.Watch(ctx, 1, "test", "task.never")
	expect("the tasks", listed, "task.a@1 (true)", "task.b@2 (true)", "task.gone deleted (true)", "that is all")
	expect("a deleted one", gone, "task.gone deleted (true)", "that is all")
	expect("one there never was", never, "that is all")
	if n := consumers(); n != 1 {
		t.Errorf("%d consumers for %d watches", n, len(all)+3)
	}
	put("task.a")
	for i := 0; i < len(all); i += 2 {
		expect("one task", all[i], "task.a@1 (true)", "that is all", "task.a@5 (false)")
		expect("the updates", all[i+1], "task.a@5 (false)")
	}
	expect("the tasks", listed, "task.a@5 (false)")
	if err := kv.Delete(ctx, "task.b"); err != nil {
		t.Fatal(err)
	}
	expect("the tasks", listed, "task.b deleted (false)")

	// A command waits for its own change
	go func() {
		time.Sleep(50 * time.Millisecond)
		raw, _ := json.Marshal(live.Projected{Stream: "S", Seq: 9, Value: json.RawMessage(`1`)})
		_, _ = kv.Put(ctx, "task.c", raw)
	}()
	if v, err := p.WaitFor(ctx, 1, "test", "task.c", 9, 5*time.Second); err != nil || v.Seq != 9 {
		t.Errorf("waited for: %+v, %v", v, err)
	}
	expect("the tasks", listed, "task.c@9 (false)")

	// Changes while a listing goes on come once, and after it
	seq = 100
	stop := make(chan struct{})
	go func() {
		defer close(stop)
		for range 300 {
			put("busy.x")
		}
	}()
	for range 20 {
		ch, err := p.Watch(ctx, 1, "test", "busy.x")
		if err != nil {
			t.Fatal(err)
		}
		last, done := uint64(0), false
		for last < 400 {
			select {
			case e := <-ch:
				if e == nil {
					done = true
				} else if e.Value.Seq <= last || e.Initial == done {
					t.Fatalf("%d after %d (initial %v, listed %v)", e.Value.Seq, last, e.Initial, done)
				} else {
					last = e.Value.Seq
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("stopped at %d", last)
			}
		}
	}
	<-stop

	end()
	expect("closed", listed, "end")
}

// A slow listener is left what is there now of each key, in the order it
// was written.
func TestSlowListener(t *testing.T) {
	l := &listener{by: map[string]*list.Element{}, wake: make(chan struct{}, 1)}
	for i, key := range []string{"a", "b", "a", "c", "b"} {
		l.hear(change{key: key, rev: uint64(i + 1)})
	}
	got := ""
	for range 3 {
		c, _ := l.next(context.Background())
		got += fmt.Sprintf("%s%d ", c.key, c.rev)
	}
	if got != "a3 c4 b5 " || l.queue.Len() != 0 {
		t.Errorf("got %s", got)
	}
}
