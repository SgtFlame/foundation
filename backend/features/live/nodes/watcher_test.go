package livenodes

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live"
)

// store is a projection store whose changes the test makes.
type store struct {
	mu     sync.Mutex
	opened []string
	open   map[string]chan *live.Entry
	folded uint64
}

func (s *store) watch(ctx context.Context, key string) (<-chan *live.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan *live.Entry, 8)
	s.opened, s.open[key] = append(s.opened, key), ch
	context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.open[key] == ch {
			delete(s.open, key)
		}
		close(ch)
	})
	return ch, nil
}

func (s *store) Get(context.Context, uint64, string, string) (live.Projected, bool, error) {
	return live.Projected{}, false, nil
}

func (s *store) Watch(ctx context.Context, _ uint64, _, key string) (<-chan *live.Entry, error) {
	ch, err := s.watch(ctx, key)
	s.change(key, 5) // as it is
	s.send(key, nil)
	return ch, err
}

func (s *store) Updates(ctx context.Context, _ uint64, _, key string) (<-chan *live.Entry, error) {
	return s.watch(ctx, key)
}

func (s *store) Folded(context.Context, uint64, string) (live.Position, error) {
	return live.Position{"S": s.folded}, nil
}

func (s *store) change(key string, seq uint64) {
	s.send(key, &live.Entry{Key: key, Value: live.Projected{Stream: "S", Seq: seq}})
}

func (s *store) send(key string, e *live.Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open[key] <- e
}

type feed struct {
	live.Feed
	ctx   context.Context
	store *store
	told  chan live.Position // of changes that did not matter
}

func (f feed) Change(_ live.Delta, pos live.Position) { f.told <- pos }

func (f feed) Args() features.ServiceArgs { return features.ServiceArgs{Ctx: f.ctx} }
func (f feed) Context() context.Context   { return f.ctx }
func (f feed) Params() json.RawMessage    { return nil }
func (f feed) Store() live.Store          { return f.store }

// What a query graph read is followed from run to run on the same watches,
// also while it runs, and nothing else makes it run again.
func TestWatcher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &store{open: map[string]chan *live.Entry{}, folded: 10}
	told := make(chan live.Position, 8)
	w := newWatcher(feed{ctx: ctx, store: s})
	follow := func(at uint64, reads ...Read) {
		t.Helper()
		if err := w.follow(reads, live.Position{"S": at}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(what string, want bool) {
		t.Helper()
		limit := 250 * time.Millisecond
		if want {
			limit = 5 * time.Second
		}
		ctx, stop := context.WithTimeout(ctx, limit)
		defer stop()
		f := w.f
		w.f = feed{ctx: ctx, store: s, told: told}
		again := w.wait(nil, live.Position{}, 0)
		w.f = f
		if again != want {
			t.Fatalf("%s: ran again %v, not %v", what, again, want)
		}
	}
	messages, app := Read{Projector: "records.record", Key: "message.*", Pattern: true}, Read{Projector: "apps.install", Key: "appInstall.nexus"}

	follow(10, messages, app, messages)
	expect("nothing changed", false)
	if len(s.opened) != 2 || !w.debounce {
		t.Fatalf("watches %v, debounced %v", s.opened, w.debounce)
	}
	s.change("message.*", 11)
	expect("a message", true)

	// Another type's records were written meanwhile: not a reason to run
	s.folded = 50
	follow(11, messages, app)
	expect("other records", false)
	if len(s.opened) != 2 {
		t.Fatalf("watched anew: %v", s.opened)
	}
	// A change while it runs
	s.change("appInstall.nexus", 51)
	time.Sleep(20 * time.Millisecond)
	follow(50, messages, app)
	expect("a change during the run", true)

	// A run tells which of a type's changes matter to it; read twice, one
	// matters when it does to either
	only := func(seqs ...uint64) Read {
		r := messages
		r.Concerns = func(e *live.Entry) bool { return slices.Contains(seqs, e.Value.Seq) }
		return r
	}
	follow(52, only(60), only(61), app)
	s.change("message.*", 59)
	expect("a change that does not matter", false)
	if pos := <-told; !pos.Reached("S", 59) {
		t.Fatalf("told %v, not that 59 was reached", pos)
	}
	s.change("message.*", 61)
	expect("a change that matters to one read", true)
	// Judged by the run it came in, not by the one before
	s.change("message.*", 62)
	time.Sleep(20 * time.Millisecond)
	follow(61, only(62), app)
	expect("a change during the run that matters to it", true)
	follow(62, only(1), messages, app)
	s.change("message.*", 63)
	expect("a read that every change matters to", true)

	// A type read for the first time, changed between the read and the watch
	follow(49, messages, app, Read{Projector: "records.record", Key: "space.*", Pattern: true})
	expect("a new pattern, behind", true)
	// A key changed since it was read, and one that was not
	follow(50, Read{Projector: "p", Key: "same", Checked: true, Seq: 5})
	expect("the key as it was read", false)
	if s.mu.Lock(); len(s.open) != 1 || w.debounce {
		t.Errorf("still open: %v", s.open)
	}
	s.mu.Unlock()
	follow(50, Read{Projector: "p", Key: "same", Checked: true, Seq: 5}, Read{Projector: "p", Key: "later", Checked: true, Seq: 4})
	expect("a key changed since", true)
	w.close()
	time.Sleep(20 * time.Millisecond)
	if s.mu.Lock(); len(s.open) != 0 {
		t.Errorf("left open: %v", s.open)
	}
	s.mu.Unlock()
}
