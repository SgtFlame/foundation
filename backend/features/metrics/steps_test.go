package metrics

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
)

type kept struct {
	mu    sync.Mutex
	parts []Part
	told  []string
}

func (k *kept) all() []Part { k.mu.Lock(); defer k.mu.Unlock(); return append([]Part{}, k.parts...) }

func keeping(t testing.TB, w Keeping) (*Keeper, *kept) {
	got := &kept{}
	k := &Keeper{Store: func(p Part) { got.mu.Lock(); got.parts = append(got.parts, p); got.mu.Unlock() },
		Tell: func(trace string) { got.mu.Lock(); got.told = append(got.told, trace); got.mu.Unlock() }}
	k.Set(w)
	UseKeeper(k)
	t.Cleanup(func() { UseKeeper(nil) })
	return k, got
}

func TestStepsOfASlowRequest(t *testing.T) {
	_, got := keeping(t, Keeping{Slow: map[string]time.Duration{KindCommand: 15 * time.Millisecond}})
	ctx := logging.WithContext(context.Background(), logging.Trace("trace-one").Tenant("7").User("9"))
	ctx, whole := Begin(ctx, KindCommand, "tasks.create")
	in, decide := Step(ctx, KindDecide, "decision")
	for range 42 {
		Note(in, KindDatabase, "query records", time.Now(), "ok")
	}
	Note(in, KindDatabase, "query records", time.Now().Add(-20*time.Millisecond), "ok") // a long one is told by itself
	decide.End("ok")
	time.Sleep(16 * time.Millisecond)
	whole.End("ok")
	whole.End("failed") // only the first counts
	Note(ctx, KindDatabase, "query late", time.Now(), "ok")

	parts := got.all()
	if len(parts) != 1 {
		t.Fatalf("kept %d parts, want 1", len(parts))
	}
	p := parts[0]
	if p.Trace != "trace-one" || p.Tenant != "7" || p.User != "9" || len(p.Steps) != 4 {
		t.Fatalf("kept %+v", p)
	}
	if s := p.Steps[1]; s.Count != 42 || s.Name != "query records" || s.Parent != p.Steps[0].ID {
		t.Errorf("the short ones are told as %+v", s)
	}
	if s := p.Steps[0]; s.Kind != KindDecide || s.Parent != p.Whole().ID {
		t.Errorf("the decision is %+v", s)
	}
	if w := p.Whole(); w.Outcome != "ok" || w.Name != "tasks.create" || w.Parent != "" {
		t.Errorf("the whole is %+v", w)
	}
}

func TestWhatIsKept(t *testing.T) {
	k, got := keeping(t, Keeping{Slow: map[string]time.Duration{KindJob: time.Minute}, Otherwise: time.Minute})
	k.Watched = func(user string) bool { return user == "9" }
	run := func(user, outcome string) int {
		before := len(got.all())
		ctx := logging.WithContext(context.Background(), logging.Trace(logging.NewTraceID()).User(user))
		_, s := Begin(ctx, KindQuery, "tasks.mine")
		s.End(outcome)
		return len(got.all()) - before
	}
	if n := run("1", "ok"); n != 0 {
		t.Errorf("a fast request left %d parts", n)
	}
	if n := run("1", "rejected"); n != 0 {
		t.Errorf("a refused request left %d parts", n)
	}
	if n := run("1", "failed"); n != 1 {
		t.Errorf("a failed request left %d parts", n)
	}
	if n := run("9", "ok"); n != 1 {
		t.Errorf("a watched person's request left %d parts", n)
	}
	k.Set(Keeping{Otherwise: time.Minute, OneIn: 20})
	n := 0
	for range 2000 {
		n += run("1", "ok")
	}
	if n < 50 || n > 170 {
		t.Errorf("one in 20 kept %d of 2000", n)
	}
	if len(got.told) != 2 { // the failed one and the watched person's; chance needs no telling
		t.Errorf("told the others of %d", len(got.told))
	}
}

// A request's parts in other processes and later work are kept with it.
func TestTheWordReachesHeldParts(t *testing.T) {
	k, got := keeping(t, Keeping{Otherwise: 15 * time.Millisecond})
	begin, first := Begin(context.Background(), KindCommand, "a") // fast
	trace, step := logging.TraceFrom(begin), StepOf(begin)
	first.End("ok")
	if len(got.all()) != 0 {
		t.Fatal("a fast command was kept")
	}
	_, job := Begin(From(context.Background(), trace, step), KindJob, "b") // slow
	time.Sleep(16 * time.Millisecond)
	job.End("ok")
	parts := got.all()
	if len(parts) != 2 || parts[1].Whole().Parent != parts[0].Whole().ID || parts[0].Trace != parts[1].Trace {
		t.Fatalf("kept %+v", parts)
	}
	// What follows is kept although it is fast
	_, fold := Begin(From(context.Background(), trace, step), KindFold, "c")
	fold.End("ok")
	if len(got.all()) != 3 {
		t.Error("the fold of a kept request was not")
	}
	// And one that another process says to keep
	other, s := Begin(context.Background(), KindService, "d")
	s.End("ok")
	k.Heard(logging.TraceFrom(other))
	if len(got.all()) != 4 {
		t.Error("what another process said to keep was not")
	}
	if len(got.told) != 1 {
		t.Errorf("told the others %d times, want once", len(got.told))
	}
}

func TestStepsStayBounded(t *testing.T) {
	k, got := keeping(t, Keeping{Otherwise: time.Nanosecond})
	ctx, whole := Begin(context.Background(), KindJob, "big")
	for i := range 10000 {
		_, s := Step(ctx, KindNode, fmt.Sprintf("node %d", i))
		s.End("ok")
	}
	for range 10000 {
		Note(ctx, KindDatabase, "query records", time.Now().Add(-time.Second), "ok")
	}
	whole.End("ok")
	p := got.all()[0]
	if len(p.Steps) != MaxSteps+1 || p.Left != 19500 {
		t.Errorf("kept %d steps and left out %d", len(p.Steps), p.Left)
	}
	k.Set(Keeping{})
	for range 50000 {
		_, s := Begin(context.Background(), KindFold, "f")
		s.End("ok")
	}
	if k.steps > holdMost || len(k.held) > holdMost || len(k.traces) > holdMost {
		t.Errorf("holds %d steps", k.steps)
	}
}

func TestNoKeeperNotesNothing(t *testing.T) {
	ctx, s := Begin(context.Background(), KindJob, "x")
	Note(ctx, KindDatabase, "y", time.Now(), "ok")
	s.End("ok")
	if ctx != context.Background() || s != nil || StepOf(ctx) != "" {
		t.Error("steps are noted without a keeper")
	}
}

// What a fast request with ten steps pays for being watched.
func BenchmarkFastRequest(b *testing.B) {
	keeping(b, Keeping{Otherwise: time.Minute, OneIn: 200})
	base := logging.WithContext(context.Background(), logging.Trace("t").User("1"))
	b.ReportAllocs()
	for b.Loop() {
		ctx, whole := Begin(base, KindCommand, "c")
		in, d := Step(ctx, KindDecide, "decision")
		for range 8 {
			Note(in, KindDatabase, "query records", time.Now(), "ok")
		}
		d.End("ok")
		whole.End("ok")
	}
}

// Reads under steps that are told together are told together too, and never
// left under a step that is not there.
func TestNotesUnderFoldedSteps(t *testing.T) {
	var got []Part
	k := &Keeper{Store: func(p Part) { got = append(got, p) }}
	k.Set(Keeping{Otherwise: time.Nanosecond})
	UseKeeper(k)
	defer UseKeeper(nil)
	ctx, whole := Begin(context.Background(), KindPage, "tasks/main")
	for range 40 {
		c, q := Step(ctx, KindQuery, "records.get")
		Note(c, KindDatabase, "read rounds", time.Now(), "ok")
		Note(c, KindDatabase, "read rounds", time.Now().Add(-20*time.Millisecond), "ok")
		q.End("ok")
	}
	whole.End("ok")
	ids, counts := map[string]bool{}, map[string]int{}
	for _, s := range got[0].Steps {
		ids[s.ID] = true
		counts[s.Kind] += s.Count
	}
	for _, s := range got[0].Steps {
		if s.Parent != "" && !ids[s.Parent] {
			t.Errorf("%s %s is under a step that is not there", s.Kind, s.Name)
		}
	}
	// The page, the queries, the short reads, and each long one
	if len(got[0].Steps) != 43 || counts[KindQuery] != 40 || counts[KindDatabase] != 80 {
		t.Errorf("%d steps, %v", len(got[0].Steps), counts)
	}
}

// Thousands of parts under one trace are not all kept, but the whole is.
func TestPartsOfOneTraceAreBounded(t *testing.T) {
	n, last := 0, ""
	k := &Keeper{Store: func(p Part) { n++; last = p.Whole().Kind }}
	k.Set(Keeping{Slow: map[string]time.Duration{KindRequest: time.Nanosecond}, Otherwise: time.Hour})
	UseKeeper(k)
	defer UseKeeper(nil)
	ctx, whole := Begin(From(context.Background(), "trace-of-many", ""), KindRequest, "POST /apps")
	k.Heard("trace-of-many")
	for range keptMost * 3 {
		_, f := Begin(From(context.Background(), "trace-of-many", StepOf(ctx)), KindFold, "records.record")
		f.End("ok")
	}
	whole.End("ok")
	if n != keptMost+1 || last != KindRequest {
		t.Errorf("%d parts were kept, the last a %s", n, last)
	}
}
