package bus

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/nats-io/nats.go/jetstream"
)

// Plan is what a transaction would commit, as decided against the
// projections as they are now (forge 77b-1).
type Plan struct {
	Area   live.Area
	Events []PlannedEvent
	// Read is the sequence each target the ops read through the bus was
	// read at, by the target's key; 0 when it had no value.
	Read map[string]uint64
	// Changed is each projected value the events change, before the first
	// op and after the last, in the order they are first changed.
	Changed []Changed
}

// PlannedEvent is one event a transaction would commit.
type PlannedEvent struct {
	Op      int             `json:"op"` // the index of the op that decided it
	Command string          `json:"command"`
	Type    string          `json:"type"`
	Target  live.Target     `json:"target"`
	Data    json.RawMessage `json:"data,omitempty"`
	Logged  *live.LoggedOp  `json:"logged,omitempty"`
	Jobs    []live.Job      `json:"jobs,omitempty"`
}

// Changed is one projected value a transaction changes; Before is nil when
// it makes it and After nil when it takes it away.
type Changed struct {
	Projector string
	Target    live.Target
	Op        int // the first op that changes it
	Before    json.RawMessage
	After     json.RawMessage
}

// Plan decides ops as Transact does and commits nothing: it gives what
// they would commit, what they read and what they change, or the problems
// of the op that refused. A batch too large to commit is refused here too.
func (b *Bus) Plan(r Request, ops []live.Op) (Plan, TransactResult) {
	ctx, step := metrics.Begin(r.Context(), metrics.KindCommand, "transaction plan")
	r.Ctx = ctx
	var out Plan
	res := b.transact(r, ops, true, func(p Plan) *live.Problem { out = p; return nil })
	step.End("ok")
	return out, res
}

// TransactIf is Transact, committing only what check accepts: it is given
// the plan each time the ops are decided, so again after a conflict, right
// before the commit, and a problem refuses the whole (forge 77b-1: apply
// exactly what was previewed).
func (b *Bus) TransactIf(r Request, ops []live.Op, check func(Plan) *live.Problem) TransactResult {
	start := time.Now()
	ctx, step := metrics.Begin(r.Context(), metrics.KindCommand, "transaction")
	r.Ctx = ctx
	res := b.transact(r, ops, false, check)
	step.End(measure(start, r, "transaction", res.Result))
	return res
}

// FindCommit looks for a request's commit among a target's events after
// the sequence after, and gives the sequence of its last event: how a
// second try learns that the first one committed.
func (b *Bus) FindCommit(ctx context.Context, tenant uint64, t live.Target, after uint64, request string) (uint64, bool, error) {
	stream, err := b.p.Stream(ctx, tenant, t.Area)
	if err != nil {
		return 0, false, err
	}
	for seq := after + 1; ; {
		m, err := stream.GetMsg(ctx, seq, jetstream.WithGetMsgSubject(t.Subjects(tenant)))
		if errors.Is(err, jetstream.ErrMsgNotFound) {
			return 0, false, nil
		}
		if err != nil {
			return 0, false, log.Wrap(err)
		}
		var e live.Event
		if json.Unmarshal(m.Data, &e) == nil && e.RequestID == request {
			last := m.Sequence
			if e.Batch != nil {
				last += uint64(e.Batch.Count - e.Batch.Index)
			}
			return last, true, nil
		}
		seq = m.Sequence + 1
	}
}
