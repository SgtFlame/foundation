package project

import (
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/nats-io/nats.go/jetstream"
)

// What follows a commit (forge 72b-2): folding it into the projections,
// which every reader waits for, and the followers' work.
var (
	folds       = metrics.Counter("axiom_projection_folds_total", "Events folded into projections, those read again included.", "projector")
	foldSeconds = metrics.Histogram("axiom_projection_fold_seconds", "How long folding an event took.", "projector")
	foldDelay   = metrics.Histogram("axiom_projection_delay_seconds", "How long after its commit an event was in the projection, which is how old what people see is.", "projector")
	follows     = metrics.Operation("axiom_follower", "Events handled by followers, the work a change causes elsewhere", "consumer")
)

// measureFold measures one event. since is when this process started the
// projector: what was committed before then is history being caught up on,
// and would drown how late the changes of now are.
func measureFold(projector string, msg jetstream.Msg, start, since time.Time) {
	folds.Inc(projector)
	foldSeconds.Since(start, projector)
	if meta, err := msg.Metadata(); err == nil && meta.Timestamp.After(since) {
		foldDelay.Since(meta.Timestamp, projector)
	}
}

// measureFollow measures a follower's event. Its name is cut to two words:
// some name the database or the type they copy as well.
func measureFollow(name string, tenant uint64, start time.Time, err error) {
	if parts := strings.SplitN(name, ".", 3); len(parts) == 3 {
		name = parts[0] + "." + parts[1]
	}
	outcome := "ok"
	if err != nil {
		outcome = "retry"
	}
	follows.Done(start, tenant, outcome, name)
}
