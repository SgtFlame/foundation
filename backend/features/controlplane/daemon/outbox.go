package daemon

import (
	"context"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
)

// OutboxRetry is how long an outbox waits after a failed send, and
// OutboxPatience how long NATS may be away before it gives up.
var (
	OutboxRetry    = time.Second
	OutboxPatience = 24 * time.Hour
)

// outbox sends one request's events in order, each until NATS has taken
// it: adding never waits, so work goes on while NATS is stopped (forge
// 23d-7c). Resent events are the same messages, dropped as duplicates.
type outbox struct {
	mu     sync.Mutex
	queue  []ctl.Event
	more   chan struct{}
	closed bool
	done   chan bool
}

func (d *Daemon) outbox(ctx context.Context) *outbox {
	o := &outbox{more: make(chan struct{}, 1), done: make(chan bool, 1)}
	go func() {
		for {
			o.mu.Lock()
			if len(o.queue) == 0 {
				closed := o.closed
				o.mu.Unlock()
				if closed {
					o.done <- true
					return
				}
				select {
				case <-o.more:
					continue
				case <-ctx.Done():
					o.done <- false
					return
				}
			}
			e := o.queue[0]
			o.queue = o.queue[1:]
			o.mu.Unlock()
			for since := time.Now(); ; {
				err := d.c.Report(ctx, e)
				if err == nil {
					break
				}
				if ctx.Err() != nil {
					o.done <- false
					return
				}
				if time.Since(since) > OutboxPatience {
					log.Error(ctx, err, "axiomd: gave up telling of request %s", e.Request)
					o.done <- true
					return
				}
				select {
				case <-time.After(OutboxRetry):
				case <-ctx.Done():
				}
			}
		}
	}()
	return o
}

func (o *outbox) add(e ctl.Event) {
	o.mu.Lock()
	o.queue = append(o.queue, e)
	o.mu.Unlock()
	o.wake()
}

func (o *outbox) wake() {
	select {
	case o.more <- struct{}{}:
	default:
	}
}

// close waits until everything was sent; false when the daemon stopped
// first.
func (o *outbox) close() bool {
	o.mu.Lock()
	o.closed = true
	o.mu.Unlock()
	o.wake()
	return <-o.done
}
