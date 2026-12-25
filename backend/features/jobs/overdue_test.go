package jobs_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/nats-io/nats.go/jetstream"
)

func every(d string) map[string]any {
	return node("event", livenodes.OnSchedule, map[string]any{"every": d})
}

// startNATS starts a server a test may stop and start again on its files.
func startNATS(t *testing.T, dir string) *natsd.Server {
	t.Helper()
	s, err := natsd.Start(context.Background(), natsd.Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// loseTimers leaves a stopped server's job queue as a crash may: its
// schedules' messages are there, and no timer for them.
func loseTimers(t *testing.T, dir string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "jetstream", "*", "streams", jobs.StreamName(features.LocalTenantID), "msgs", "sched.db"))
	if len(files) != 1 {
		t.Fatalf("NATS keeps its schedules' timers elsewhere now: %v", files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil || len(b) < 17 || b[0] != 1 {
		t.Fatalf("NATS keeps its schedules' timers differently now: %v %x", err, b)
	}
	b = b[:17] // version, how many, and the sequence they are complete up to
	binary.LittleEndian.PutUint64(b[1:], 0)
	if err := os.WriteFile(files[0], b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A trigger whose schedule NATS no longer fires, though its message is
// still in the stream, runs again: the missed tick once, however many
// runners there are, then at its times (forge 099-026).
func TestStoppedSchedulesAreMended(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	srv := startNATS(t, dir)
	f := setupOn(t, fast, srv)
	f.notes(map[string]map[string]any{"tick": every("3s")})
	a := f.startWith(jobs.Options{Name: "a", Discover: 200 * time.Millisecond, Overdue: time.Second})
	f.hits.wait(t, "tick", 1, 8*time.Second)
	time.Sleep(700 * time.Millisecond)
	a.Close()
	f.runner.Close()
	f.p.Close()
	srv.Close()
	loseTimers(t, dir)

	srv = startNATS(t, dir)
	f = setupOn(t, fast, srv)
	time.Sleep(5 * time.Second)
	s, err := srv.JS().Stream(context.Background(), jobs.StreamName(features.LocalTenantID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetLastMsgForSubject(context.Background(), jobs.ScheduleSubject(features.LocalTenantID, "notes", "tick")); err != nil {
		t.Fatalf("the schedule's message is gone: %v", err)
	}
	if _, err := s.GetLastMsgForSubject(context.Background(), jobs.RunSubject(features.LocalTenantID, "", "trigger:notes/tick")); err == nil {
		t.Fatal("NATS still fires the schedule, so this tests nothing")
	}
	for _, name := range []string{"b", "c"} {
		f.startWith(jobs.Options{Name: name, Discover: 200 * time.Millisecond, Overdue: time.Second})
	}
	got := f.hits.wait(t, "tick", 3, 14*time.Second)
	for i := 1; i < 3; i++ {
		if gap := got[i].Start.Sub(got[i-1].Start); gap < 2*time.Second || gap > 4500*time.Millisecond {
			t.Errorf("tick %d came %v after the one before, want about 3s", i, gap)
		}
	}
}

// A schedule that works is left as it is by a runner that starts, so a
// daily trigger still runs on a server restarted more often than that, and
// nothing runs beside its ticks.
func TestWorkingSchedulesAreLeftAlone(t *testing.T) {
	t.Parallel()
	f := setup(t, fast)
	f.notes(map[string]map[string]any{"tick": every("4s"), "daily": every("24h")})
	start := time.Now()
	set := func() uint64 {
		s, err := f.srv.JS().Stream(context.Background(), jobs.StreamName(features.LocalTenantID))
		if err != nil {
			t.Fatal(err)
		}
		m, err := s.GetLastMsgForSubject(context.Background(), jobs.ScheduleSubject(features.LocalTenantID, "notes", "daily"))
		if err != nil {
			t.Fatal(err)
		}
		return m.Sequence
	}
	var first uint64
	for i := range 6 {
		x := f.startWith(jobs.Options{Name: "a", AckWait: time.Second, Discover: 200 * time.Millisecond, Overdue: time.Second})
		time.Sleep(1900 * time.Millisecond)
		if i == 0 {
			first = set()
		}
		x.Close()
	}
	if last := set(); last != first {
		t.Errorf("the daily schedule was set again: message %d, then %d", first, last)
	}
	if n, most := len(f.hits.named("tick")), int(time.Since(start)/(4*time.Second)); n < 1 || n > most {
		t.Errorf("%d ticks, want 1 to %d", n, most)
	}
	if n := len(f.hits.named("daily")); n != 0 {
		t.Errorf("the daily trigger ran %d times", n)
	}
	// Uninstalled, nothing is left to find missing when it is installed again
	f.startWith(jobs.Options{Name: "b", AckWait: time.Second, Discover: 200 * time.Millisecond, Overdue: time.Second})
	f.lifecycle("app.uninstall", map[string]any{})
	time.Sleep(700 * time.Millisecond)
	kv, err := f.srv.JS().KeyValue(context.Background(), "jobs_ticks_1")
	if err != nil {
		t.Fatal(err)
	}
	if e, err := kv.Get(context.Background(), "notes.daily"); err == nil {
		t.Errorf("still noted after the uninstall: %s", e.Value())
	}
}

// A release after a restore counts schedules from then: what they missed
// while held runs only when asked for.
func TestReleasedSchedulesCountFromNow(t *testing.T) {
	t.Parallel()
	f := setup(t, fast)
	kv, err := f.srv.JS().CreateKeyValue(context.Background(), natsd.KV(jetstream.KeyValueConfig{Bucket: "jobs_ticks_1"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kv.Put(context.Background(), "notes.daily", []byte(`{"schedule":"@every 24h0m0s","last":"2026-01-01T00:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	if err := jobs.SettleHeld(context.Background(), f.deps, features.LocalTenantID, nil, nil); err != nil {
		t.Fatal(err)
	}
	e, err := kv.Get(context.Background(), "notes.daily")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Schedule string
		Last     time.Time
	}
	if err := json.Unmarshal(e.Value(), &v); err != nil || v.Schedule != "@every 24h0m0s" || time.Since(v.Last) > time.Minute {
		t.Errorf("%s %v", e.Value(), err)
	}
}
