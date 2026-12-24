package bus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
)

type count struct {
	Value int `json:"value"`
}

func setup(t *testing.T) (*bus.Bus, *project.Projections) {
	reg := extensions.NewRegistry()
	live.Projectors.Register(reg, live.Projector{
		Descriptor: extensions.Descriptor{ID: "test.counter"}, Title: "Counters", Area: live.AppArea("test"),
		Fold: func(f live.Fold) (json.RawMessage, error) {
			var c count
			if f.State != nil {
				_ = json.Unmarshal(f.State, &c)
			}
			c.Value++
			return json.Marshal(c)
		},
	})
	live.Commands.Register(reg, live.Command{
		Descriptor: extensions.Descriptor{ID: "test.increment"}, Title: "Increment", Area: live.AppArea("test"), TargetType: "counter",
		Projection: "test.counter", Action: "test.write", Events: []string{"incremented"},
		Decide: func(d live.Decision) ([]live.NewEvent, []live.Problem) {
			return []live.NewEvent{{Type: "incremented", Data: map[string]int{"by": 1}}}, nil
		},
	})
	var made int
	live.Commands.Register(reg, live.Command{
		Descriptor: extensions.Descriptor{ID: "test.make"}, Title: "Make", Area: live.AppArea("test"), TargetType: "counter",
		Projection: "test.counter", Action: "test.write", Events: []string{"incremented"},
		NewTarget: func() string { made++; return fmt.Sprintf("made%d", made) },
		Args:      json.RawMessage(`{"type":"object","properties":{"events":{"type":"integer"}}}`),
		Decide: func(d live.Decision) ([]live.NewEvent, []live.Problem) {
			var a struct{ Events int }
			_ = json.Unmarshal(d.Args, &a)
			return slices.Repeat([]live.NewEvent{{Type: "incremented", Data: map[string]int{"by": 1}}}, a.Events), nil
		},
	})
	srv := natsd.StartTest(t)
	p := project.New(srv.JS(), reg)
	t.Cleanup(p.Close)
	return bus.New(p), p
}

func request(id string) bus.Request {
	return bus.Request{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}, ID: id, Type: "test.increment", Target: "main"}
}

func TestConcurrentCommandsAllApply(t *testing.T) {
	b, p := setup(t)
	var wg sync.WaitGroup
	var last uint64
	var mu sync.Mutex
	for conn := 0; conn < 2; conn++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var inner sync.WaitGroup
			for i := 0; i < 50; i++ {
				inner.Add(1)
				go func() {
					defer inner.Done()
					res := b.Execute(request(fmt.Sprintf("c%d-%d", conn, i)))
					if res.Common.Code != 200 {
						t.Errorf("command failed: %+v", res)
						return
					}
					mu.Lock()
					last = max(last, res.Seq)
					mu.Unlock()
				}()
			}
			inner.Wait()
		}()
	}
	wg.Wait()
	v, err := p.WaitFor(context.Background(), features.LocalTenantID, "test.counter", "counter.main", last, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var c count
	_ = json.Unmarshal(v.Value, &c)
	if c.Value != 100 {
		t.Fatalf("counter is %d, want 100", c.Value)
	}
}

func TestResentCommandAppliesOnce(t *testing.T) {
	b, p := setup(t)
	first := b.Execute(request("same"))
	b.Execute(request("other"))
	again := b.Execute(request("same"))
	if first.Common.Code != 200 || again.Common.Code != 200 {
		t.Fatalf("failed: %+v %+v", first, again)
	}
	if !again.Duplicate || again.Seq != first.Seq {
		t.Fatalf("resent command was not dropped as a duplicate: first %+v, again %+v", first, again)
	}
	v, _ := p.WaitFor(context.Background(), features.LocalTenantID, "test.counter", "counter.main", 2, 5*time.Second)
	var c count
	_ = json.Unmarshal(v.Value, &c)
	if c.Value != 2 {
		t.Fatalf("counter is %d, want 2", c.Value)
	}
}

// Resent without a target, a command that makes its own is acked with the
// one it was committed with, or with none where that is not known, never
// with the one the second decision made (forge 77a-1).
func TestResentCommandNamesWhatItMade(t *testing.T) {
	b, _ := setup(t)
	for events, want := range map[int]string{1: "the first's", 2: ""} {
		r := request(fmt.Sprintf("make%d", events))
		r.Type, r.Target, r.Args = "test.make", "", json.RawMessage(fmt.Sprintf(`{"events":%d}`, events))
		first, again := b.Execute(r), b.Execute(r)
		if first.Common.Code != 200 || first.Target == "" || !again.Duplicate {
			t.Fatalf("%d events: %+v, then %+v", events, first, again)
		}
		if want != "" {
			want = first.Target
		}
		if again.Target != want {
			t.Errorf("%d events made %q; resent, the ack names %q, want %q", events, first.Target, again.Target, want)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	b, _ := setup(t)
	r := request("x")
	r.Type = "nope"
	if res := b.Execute(r); res.Common.Code != 404 {
		t.Fatalf("got %+v", res)
	}
}

// A projector no one has read yet folds its stream from its first read:
// SettleOnce makes that read wait for what the stream held (forge 26d-4).
func TestFirstReadSettlesAColdProjector(t *testing.T) {
	b, p := setup(t)
	for i := 0; i < 300; i++ {
		if res := b.Execute(request(fmt.Sprintf("r%d", i))); res.Common.Code != 200 {
			t.Fatalf("command failed: %+v", res)
		}
	}
	// Another process with a projector over the same stream it never started
	reg := extensions.NewRegistry()
	live.Projectors.Register(reg, live.Projector{
		Descriptor: extensions.Descriptor{ID: "test.cold"}, Title: "Cold counters", Area: live.AppArea("test"), Types: []string{"counter"},
		Fold: func(f live.Fold) (json.RawMessage, error) {
			var c count
			if f.State != nil {
				_ = json.Unmarshal(f.State, &c)
			}
			c.Value++
			return json.Marshal(c)
		},
	})
	p2 := project.New(p.JetStream(), reg)
	t.Cleanup(p2.Close)
	ctx := context.Background()
	p2.SettleOnce(ctx, features.LocalTenantID, "test.cold", 10*time.Second)
	v, ok, err := p2.Get(ctx, features.LocalTenantID, "test.cold", "counter.main")
	if err != nil || !ok {
		t.Fatalf("no value: %v", err)
	}
	var c count
	_ = json.Unmarshal(v.Value, &c)
	if c.Value != 300 {
		t.Fatalf("the first read saw %d of 300", c.Value)
	}
	// Later reads do not wait again
	start := time.Now()
	p2.SettleOnce(ctx, features.LocalTenantID, "test.cold", 10*time.Second)
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("the second settle took %v", d)
	}
}
