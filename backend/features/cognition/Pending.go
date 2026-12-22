package cognition

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// PendingType is the data type of a Pending handle (forge 49d-1).
const PendingType = "pending"

// Pending is work a run started in the background (forge 49d-1: *Start
// graph*, *Start tool*) and collects with *Await*. It runs on a context
// derived from its run's, so it carries the run's principal, sandbox and
// dry run, and it ends with the run: nothing a branch starts outlives it.
// It is safe to read from several goroutines.
type Pending struct {
	What    string // what it runs, for traces: graph:<id> or tool:<name>
	Started time.Time

	cancel  context.CancelFunc
	done    chan struct{}
	mu      sync.Mutex
	outputs Values
	err     error
	took    time.Duration
}

// Launch starts work on a context derived from x's run and returns its
// handle at once. run gets service arguments carrying that context; its
// outputs or error are what Await gives.
func Launch(x *Exec, what string, run func(args features.ServiceArgs) (Values, error)) *Pending {
	ctx, cancel := context.WithCancel(x.Context())
	p := &Pending{What: what, Started: time.Now(), cancel: cancel, done: make(chan struct{})}
	args := x.ServiceArgs
	args.Ctx = ctx
	go func() {
		defer close(p.done)
		defer cancel()
		var out Values
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					metrics.Panicked(ctx, "graph", what, r)
					err = fmt.Errorf("%s stopped: %v", what, r)
				}
			}()
			out, err = run(args)
		}()
		if err == nil && ctx.Err() != nil {
			err = fmt.Errorf("%s was cancelled: %w", what, ctx.Err())
		}
		p.mu.Lock()
		p.outputs, p.err, p.took = out, err, time.Since(p.Started)
		p.mu.Unlock()
	}()
	return p
}

// Done is closed once the work has ended, however it ended.
func (p *Pending) Done() <-chan struct{} { return p.done }

// Cancel ends the work if it is still running; its result is then an error.
func (p *Pending) Cancel() { p.cancel() }

// Result is the work's outputs and error; ok is false while it runs.
func (p *Pending) Result() (out Values, err error, ok bool) {
	select {
	case <-p.done:
	default:
		return nil, nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.outputs, p.err, true
}

// MarshalJSON is how a trace shows a handle: what it runs and how it ended.
func (p *Pending) MarshalJSON() ([]byte, error) {
	v := map[string]any{"pending": p.What}
	if out, err, ok := p.Result(); ok {
		p.mu.Lock()
		v["ms"] = p.took.Milliseconds()
		p.mu.Unlock()
		if err != nil {
			v["error"] = err.Error()
		} else {
			v["outputs"] = out
		}
	} else {
		v["running"] = true
	}
	return json.Marshal(v)
}

// PendingsOf reads Await's input: one handle, or a list of them.
func PendingsOf(v any) ([]*Pending, error) {
	switch t := v.(type) {
	case *Pending:
		return []*Pending{t}, nil
	case []*Pending:
		return t, nil
	case []any:
		out := make([]*Pending, 0, len(t))
		for i, item := range t {
			p, ok := item.(*Pending)
			if !ok {
				return nil, fmt.Errorf("item %d is not a handle from Start graph or Start tool, but %T", i, item)
			}
			out = append(out, p)
		}
		return out, nil
	case nil:
		return nil, fmt.Errorf("no handles to await")
	}
	return nil, fmt.Errorf("%T is not a handle from Start graph or Start tool", v)
}
