package ctl

import (
	"context"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/nats-io/nats.go/jetstream"
)

// LeaseTTL is how long a lease outlives a holder that stopped without
// giving it back. Leases share a bucket, so they share it too. Tests
// shorten it before anything is made.
var LeaseTTL = 30 * time.Second

// Lease is work that every process could do and one does at a time (forge
// 72b-1), such as reading NATS's figures. It is for work that does no harm
// when two do it for a moment: a holder that hangs may believe in its lease
// a little too long. Anything stricter commits with an expected sequence.
type Lease struct {
	js     jetstream.JetStream
	key    string
	holder string

	mu    sync.Mutex
	until time.Time
	rev   uint64
}

// NewLease is the lease on the work key for the process holder; Run takes
// it.
func NewLease(js jetstream.JetStream, key, holder string) *Lease {
	return &Lease{js: js, key: key, holder: holder}
}

// Held is whether this process holds it now.
func (l *Lease) Held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Now().Before(l.until)
}

// Run takes the lease when it is free and keeps it, until ctx ends; then it
// gives it back, so another process need not wait for it to run out.
func (l *Lease) Run(ctx context.Context) {
	var kv jetstream.KeyValue
	for {
		if kv == nil {
			var err error
			kv, err = l.js.CreateOrUpdateKeyValue(ctx, natsd.KV(jetstream.KeyValueConfig{Bucket: LeasesBucket,
				Description: "Work that one process does at a time, and which does it", History: 1, TTL: LeaseTTL, Storage: jetstream.FileStorage}))
			if err != nil {
				kv = nil
				if ctx.Err() == nil {
					log.Warn(ctx, "the bucket of leases cannot be made yet: %v", err)
				}
			}
		}
		if kv != nil {
			l.try(ctx, kv)
		}
		select {
		case <-ctx.Done():
			l.mu.Lock()
			held, rev := time.Now().Before(l.until), l.rev
			l.until = time.Time{}
			l.mu.Unlock()
			if held && kv != nil {
				last, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				_ = kv.Delete(last, l.key, jetstream.LastRevision(rev))
				stop()
			}
			return
		case <-time.After(LeaseTTL / 6):
		}
	}
}

func (l *Lease) try(ctx context.Context, kv jetstream.KeyValue) {
	ctx, stop := context.WithTimeout(ctx, LeaseTTL/6)
	defer stop()
	from := time.Now()
	l.mu.Lock()
	rev := l.rev
	l.mu.Unlock()
	var err error
	if rev != 0 {
		rev, err = kv.Update(ctx, l.key, []byte(l.holder), rev)
	} else {
		rev, err = kv.Create(ctx, l.key, []byte(l.holder))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case err == nil:
		l.rev, l.until = rev, from.Add(LeaseTTL*2/3)
	case !time.Now().Before(l.until):
		l.rev = 0 // another's, or run out: take it as anybody would
	}
}
