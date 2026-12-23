package engine

import (
	"context"
	"errors"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// Blueprints as they run (forge 72b-2), sandboxed tests left out. A graph
// another one calls is a run of its own, inside its caller's time.
var graphRuns = metrics.Operation("axiom_blueprint", "Runs of blueprints, by the kind of graph (type)", "type")

func measure(ctx context.Context, start time.Time, tenant uint64, kind string, err error) string {
	outcome := "ok"
	switch {
	case err == nil:
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		outcome = "timeout"
	case ctx.Err() != nil:
		outcome = "stopped"
	default:
		outcome = "failed"
	}
	graphRuns.Done(start, tenant, outcome, kind)
	return outcome
}
