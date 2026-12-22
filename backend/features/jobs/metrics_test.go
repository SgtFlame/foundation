package jobs_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/metrics/metricstest"
)

// What was done is what was counted (forge 72b-2): commands that worked
// and were refused, the events they made, jobs that ran and died, the
// graphs they ran and the queries they made of the database.
func TestTheFiguresTellWhatWasDone(t *testing.T) {
	f := setup(t, jobs.Settings{MaxConcurrent: 4, MaxAttempts: 2, BackoffSeconds: 1, MaxBackoffSeconds: 1, DoneHours: 24})
	before := metricstest.Read(t)
	f.publishGraph("work", action("a", nil))
	f.publishGraph("bad", map[string]any{"name": "Bad", "kind": "server.action",
		"nodes": []any{node("event", "event.call", nil), node("msg", "data.expression", map[string]any{"expr": `"no"`, "type": "string"}), node("fail", "jobs.fail", map[string]any{"retryable": true})},
		"edges": edges("event.then -> fail.then", "msg.value -> fail.message")})
	f.start("one", time.Second)
	for _, id := range []string{"w1", "w2", "w3"} {
		f.enqueue(jobs.Request{ID: id, Graph: "work", Inputs: json.RawMessage(`{"value":1}`)})
	}
	f.enqueue(jobs.Request{ID: "dies", Graph: "bad"})
	for _, id := range []string{"w1", "w2", "w3"} {
		f.until(id, "done", 5*time.Second, status(jobs.StatusDone))
	}
	f.until("dies", "dead", 8*time.Second, status(jobs.StatusDead))
	for _, name := range []string{"One", "Two"} {
		f.ok("entity.create", strings.ToLower(name), map[string]any{"name": name})
	}
	if res := f.do("entity.addField", "one", map[string]any{"name": "x", "type": "nonsense"}); res.Common.Code < 400 {
		t.Fatalf("not refused: %+v", res)
	}
	f.do("no.such", "x", nil)

	now := metricstest.Read(t)
	for series, want := range map[string]float64{
		`axiom_command_total{command="entity.create",outcome="ok"}`:         2,
		`axiom_command_total{command="entity.addField",outcome="rejected"}`: 1,
		`axiom_command_total{command="other",outcome="unknown"}`:            1,
		`axiom_command_total{command="job.enqueue",outcome="ok"}`:           4,
		`axiom_job_total{queue="default",outcome="ok"}`:                     3,
		`axiom_job_total{queue="default",outcome="retry"}`:                  1,
		`axiom_job_total{queue="default",outcome="dead"}`:                   1,
		`axiom_job_running{queue="default"}`:                                0,
		`axiom_job_wait_seconds_count{queue="default"}`:                     4,
		`axiom_blueprint_total{type="server.action",outcome="ok"}`:          3,
		`axiom_blueprint_total{type="server.action",outcome="failed"}`:      2,
	} {
		if got := now.Since(before, series); got != want {
			t.Errorf("%s grew by %v, want %v", series, got, want)
		}
	}
	for _, series := range []string{
		`axiom_command_tenant_total{tenant="1"}`,
		`axiom_projection_folds_total{projector="jobs.job"}`,
		`axiom_projection_delay_seconds_count{projector="jobs.job"}`,
		`axiom_database_statements_total{table="cognition_runs",operation="create",outcome="ok"}`,
	} {
		if now.Since(before, series) <= 0 {
			t.Errorf("%s did not grow", series)
		}
	}
}
