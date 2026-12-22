package jobs_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/hold"
	"github.com/SgtFlame/foundation/backend/features/hold/release"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
)

// A restored server's work waits until an administrator decides it (forge
// 23d-7d): nothing runs while held, a release that leaves a job undecided
// changes nothing, a canceled job never runs, a kept one runs once, and a
// schedule whose times passed runs only if asked, once.
func TestHeldWork(t *testing.T) {
	f := setup(t, fast)
	ctx := context.Background()
	for _, n := range []string{"keep", "drop", "later", "again"} {
		f.publishGraph("g-"+n, action(n, nil))
	}
	f.publishGraph("g-running", action("running", map[string]any{"block": true}))
	f.notes(map[string]map[string]any{
		"tick":  node("event", livenodes.OnSchedule, map[string]any{"every": "1s"}),
		"quiet": node("event", livenodes.OnSchedule, map[string]any{"every": "1s"}),
	})

	// The server as the backup found it: its schedules set, a job running
	a := f.start("a", time.Second)
	f.enqueue(jobs.Request{ID: "running", Graph: "g-running"})
	f.until("running", "running", 5*time.Second, status(jobs.StatusRunning))
	f.hits.wait(t, "tick", 1, 5*time.Second)
	f.hits.wait(t, "quiet", 1, 5*time.Second)
	a.Close()
	f.enqueue(jobs.Request{ID: "keep", Graph: "g-keep"})
	f.enqueue(jobs.Request{ID: "drop", Graph: "g-drop", Inputs: json.RawMessage(`{"value":"post-7","long":"` + strings.Repeat("x", 100) + `"}`)})
	f.enqueue(jobs.Request{ID: "later", Graph: "g-later", RunAt: time.Now().Add(time.Hour)})
	time.Sleep(200 * time.Millisecond)
	ticks, quiet := len(f.hits.named("tick")), len(f.hits.named("quiet"))

	// Restored: two processes, each holding the work, one started without
	// the flag
	since := time.Now().Add(-time.Hour).Truncate(time.Second).UTC()
	prepared := 0
	open := func(at string) *hold.Hold {
		h, err := hold.Open(ctx, f.srv.JS(), at, func(context.Context) error { prepared++; return nil })
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	one, two := open(since.Format(time.RFC3339)), open("")
	if !one.Held() || !two.Held() || prepared != 1 || !two.State().Since.Equal(since) {
		t.Fatalf("held %v %v, prepared %d, %+v", one.Held(), two.Held(), prepared, two.State())
	}
	for i, h := range []*hold.Hold{one, two} {
		go func() {
			if h.Wait(ctx) {
				f.start([]string{"b", "c"}[i], time.Second)
			}
		}()
	}
	time.Sleep(2500 * time.Millisecond)
	if n := len(f.hits.named("keep")) + len(f.hits.named("drop")); n != 0 || len(f.hits.named("tick")) != ticks {
		t.Fatalf("work ran while held: %d jobs, %d ticks", n, len(f.hits.named("tick"))-ticks)
	}

	deps := release.Deps{Hold: one, Jobs: f.deps, Tenants: func(context.Context) ([]release.Tenant, error) {
		return []release.Tenant{{ID: features.LocalTenantID, Name: "Default"}}, nil
	}}
	l, err := release.List(ctx, deps)
	if err != nil || len(l.Tenants) != 1 {
		t.Fatalf("%v %+v", err, l)
	}
	due := map[string]string{}
	for _, j := range l.Tenants[0].Jobs {
		due[j.ID] = j.Status
		if j.ID == "drop" && j.About != "value post-7" {
			t.Errorf("about: %q", j.About)
		}
	}
	if due["running"] != jobs.StatusRunning || due["keep"] == "" || due["drop"] == "" || due["later"] != "" {
		t.Errorf("due: %+v", l.Tenants[0].Jobs)
	}
	if s := l.Tenants[0].Schedules; len(s) != 2 || s[0].Trigger != "quiet" || s[1].Trigger != "tick" || s[1].Times < 2 {
		t.Errorf("schedules: %+v", s)
	}

	// Undecided: still held, nothing changed
	c := release.Choice{Tenant: features.LocalTenantID, Run: []string{"keep"}, Cancel: []string{"drop"}, Once: []string{"notes/tick"}}
	left, err := release.Release(ctx, deps, []release.Choice{c}, "test")
	if err != nil || left == nil || !one.Held() || f.job("drop").Finished() {
		t.Fatalf("an undecided release: %v %+v held %v", err, left, one.Held())
	}
	c.Cancel = append(c.Cancel, "running")
	for _, j := range l.Tenants[0].Jobs { // ticks the first server had begun
		if j.ID != "keep" && j.ID != "drop" && j.ID != "running" {
			c.Cancel = append(c.Cancel, j.ID)
		}
	}
	// Between the settling and the release nothing is left but one tick
	if err := jobs.SettleHeld(ctx, f.deps, features.LocalTenantID, c.Cancel, c.Once); err != nil {
		t.Fatal(err)
	}
	if left, err = release.Release(ctx, deps, []release.Choice{c}, "test"); err != nil || left != nil {
		t.Fatalf("release: %v %+v", err, left)
	}
	if one.Held() {
		t.Error("still held")
	}
	f.hits.wait(t, "keep", 1, 8*time.Second)
	f.hits.wait(t, "tick", ticks+2, 8*time.Second) // now, then at its times
	f.hits.wait(t, "quiet", quiet+1, 8*time.Second)
	time.Sleep(time.Second)
	if k, d, r := len(f.hits.named("keep")), len(f.hits.named("drop")), len(f.hits.named("running")); k != 1 || d != 0 || r != 0 {
		t.Errorf("ran keep %d, drop %d, running %d; want 1, 0, 0", k, d, r)
	}
	if s := f.job("running").Status; s != jobs.StatusDead {
		t.Errorf("the job that was running is %s", s)
	}
	if two.Held() {
		t.Error("the other process is still held")
	}

	// Restarted with the same flag it is not held again; a later restore is
	if open(since.Format(time.RFC3339)).Held() || prepared != 1 {
		t.Error("held again for the same backup")
	}
	if !open(since.Add(time.Minute).Format(time.RFC3339)).Held() {
		t.Error("a second restore is not held")
	}
	if _, err := hold.Open(ctx, f.srv.JS(), "yesterday", nil); err == nil {
		t.Error("a bad time was taken")
	}
}
