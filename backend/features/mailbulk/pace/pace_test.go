package pace_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/pace"
	"github.com/nats-io/nats.go/jetstream"
)

// Several processes (each its own NATS connection) taking from one
// connection's cap never exceed it, and the pace spaces the grants.
func TestSharedCap(t *testing.T) {
	srv := natsd.StartTest(t)
	ctx := context.Background()
	l := pace.Limits{Daily: 1000, PerSecond: 1e6}
	now := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	total := 0
	var wg sync.WaitGroup
	for p := 0; p < 4; p++ {
		nc, err := srv.Connect("proc")
		if err != nil {
			t.Fatal(err)
		}
		defer nc.Close()
		js, _ := jetstream.New(nc)
		kv, err := pace.Open(ctx, js, 1)
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				g, err := pace.Take(ctx, kv, "conn-1", 37, l, now)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				total += g.Granted
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if total != 1000 {
		t.Fatalf("granted %d, want exactly the cap 1000", total)
	}
	kv, _ := pace.Open(ctx, srv.JS(), 1)
	g, _ := pace.Take(ctx, kv, "conn-1", 5, l, now)
	if g.Granted != 0 || !g.ResumeAt.Equal(time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("over the cap: %+v", g)
	}
	if g, _ := pace.Take(ctx, kv, "conn-1", 5, l, now.Add(24*time.Hour)); g.Granted != 5 || g.UsedToday != 5 {
		t.Fatalf("the next day: %+v", g)
	}
}

func TestPace(t *testing.T) {
	srv := natsd.StartTest(t)
	ctx := context.Background()
	kv, _ := pace.Open(ctx, srv.JS(), 1)
	l := pace.Limits{PerSecond: 10}
	now := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	a, _ := pace.Take(ctx, kv, "c", 50, l, now)
	b, _ := pace.Take(ctx, kv, "c", 50, l, now)
	if a.Granted != 50 || a.Wait != 0 || b.Granted != 50 || b.Wait != 5000 {
		t.Fatalf("%+v %+v", a, b)
	}
	// a wait past MaxWait reserves nothing
	for i := 0; i < 60; i++ {
		_, _ = pace.Take(ctx, kv, "c", 50, l, now)
	}
	g, _ := pace.Take(ctx, kv, "c", 50, l, now)
	if g.Granted != 0 || g.ResumeAt.Sub(now) <= pace.MaxWait {
		t.Fatalf("%+v", g)
	}
}
