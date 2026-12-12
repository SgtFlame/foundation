package jobs_test

import (
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/jobs"
)

// A placed queue's jobs wait for the worker that names it and run only
// there; the worker takes no other queue's jobs (forge 49i-1).
func TestPlacedQueueRunsOnItsWorker(t *testing.T) {
	f := setup(t, fast)
	f.publishGraph("work", action("p", nil))
	f.start("web", time.Second)

	f.enqueue(jobs.Request{ID: "placed", Graph: "work", Queue: "placed-w1"})
	time.Sleep(time.Second)
	if n := len(f.hits.named("p")); n != 0 {
		t.Fatalf("a placed job ran on a runner that does not name its queue (%d)", n)
	}
	f.startWith(jobs.Options{Name: "w1", AckWait: time.Second, Discover: 200 * time.Millisecond, Queues: []string{"placed-w1"}})
	f.hits.wait(t, "p", 1, 5*time.Second)
	j := f.until("placed", "done", 3*time.Second, status(jobs.StatusDone))
	if len(j.Runs) != 1 || j.Runs[0].Runner != "w1" {
		t.Errorf("runs: %+v", j.Runs)
	}

	// The default queue stays with the other runners
	for i := range 4 {
		f.enqueue(jobs.Request{ID: "plain" + string(rune('a'+i)), Graph: "work"})
	}
	f.hits.wait(t, "p", 5, 5*time.Second)
	for i := range 4 {
		j := f.until("plain"+string(rune('a'+i)), "done", 3*time.Second, status(jobs.StatusDone))
		if len(j.Runs) != 1 || j.Runs[0].Runner != "web" {
			t.Errorf("a default job ran on %+v", j.Runs)
		}
	}
}
