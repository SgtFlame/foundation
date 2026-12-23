package jobs

import (
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// Jobs as they run (forge 72b-2).
var (
	runs    = metrics.Operation("axiom_job", "Runs of jobs, a job tried again counting again", "queue")
	running = metrics.Gauge("axiom_job_running", "Jobs running now.", "queue")
	waited  = metrics.Histogram("axiom_job_wait_seconds", "How long jobs waited for a free runner after they were due.", "queue")
	appRuns = metrics.Counter("axiom_job_app_total", "Runs of jobs, by the app whose job it is and how they ended.", "app", "outcome")
)

// measuring counts a job as running until what it returns is given how its
// run ended.
func measuring(tenant uint64, j Job) func(outcome string) string {
	start := time.Now()
	queue := j.Queue
	if strings.HasPrefix(queue, "placed-") {
		queue = "placed" // an assignment's own worker, one queue each
	}
	if j.Attempts <= 1 {
		due := j.EnqueuedAt
		if j.RunAt.After(due) {
			due = j.RunAt
		}
		if !due.IsZero() {
			waited.Observe(max(start.Sub(due).Seconds(), 0), queue)
		}
	}
	running.Add(1, queue)
	return func(outcome string) string {
		running.Add(-1, queue)
		if outcome == OutcomeDone {
			outcome = "ok"
		}
		runs.Done(start, tenant, outcome, queue)
		appRuns.Inc(j.App, outcome)
		return outcome
	}
}
