package project

import (
	"context"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/logging"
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

// followerLabel is a follower's name cut to two words: some name the
// database or the type they copy as well.
func followerLabel(name string) string {
	if parts := strings.SplitN(name, ".", 3); len(parts) == 3 {
		return parts[0] + "." + parts[1]
	}
	return name
}

// followed begins the part of a request (forge 72e-1) that handling an
// event it committed is. An event from before this process followed is
// history being caught up on, and nobody's request.
func followed(ctx context.Context, msg jetstream.Msg, since time.Time, kind, name string) (context.Context, *metrics.Timing) {
	trace := msg.Headers().Get(live.HeaderTrace)
	if trace == "" {
		return ctx, nil
	}
	if meta, err := msg.Metadata(); err != nil || meta.Timestamp.Before(since) {
		return ctx, nil
	}
	if tenant, _, ok := strings.Cut(strings.TrimPrefix(msg.Subject(), "evt."), "."); ok {
		ctx = logging.WithContext(ctx, logging.FromContext(ctx).Tenant(tenant))
	}
	return metrics.Begin(metrics.From(ctx, trace, msg.Headers().Get(live.HeaderStep)), kind, name)
}

// measureFollow measures a follower's event.
func measureFollow(name string, tenant uint64, start time.Time, err error) string {
	outcome := "ok"
	if err != nil {
		outcome = "retry"
	}
	follows.Done(start, tenant, outcome, followerLabel(name))
	return outcome
}
