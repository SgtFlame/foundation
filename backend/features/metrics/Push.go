package metrics

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
)

var log = logging.In("metrics")

// Every is how often a program sends its figures.
const Every = 15 * time.Second

// Pusher sends this program's metrics, and what Collect adds, every
// Every. What cannot be sent waits and arrives afterwards with its own
// times: on disk under Dir up to MaxBytes, or in memory up to an hour.
type Pusher struct {
	// Send gives the store a gzipped batch and says what it answered; an
	// error is that nothing did.
	Send func(ctx context.Context, zipped []byte) (status int, text string, err error)
	// Collect adds readings, and returns within a few seconds (nil: none).
	Collect func(ctx context.Context, b *Batch)
	// Only leaves out what the program itself counts: just what Collect adds.
	Only bool
	// Dir keeps what waits, when given; MaxBytes is the most of it (50 MB).
	Dir      string
	MaxBytes int64
	// Every is Every, Retry the first wait after a failure (1 s).
	Every, Retry time.Duration

	mu    sync.Mutex
	queue []item // the oldest first
	wake  chan struct{}
}

type item struct {
	at   int64 // ms: the file's name too
	body []byte
}

const inMemory = 4 // batches kept before they go to Dir

// Run sends until ctx ends.
func (p *Pusher) Run(ctx context.Context) {
	if p.Every == 0 {
		p.Every = Every
	}
	if p.Retry == 0 {
		p.Retry = time.Second
	}
	if p.MaxBytes == 0 {
		p.MaxBytes = 50 << 20
	}
	if p.Dir != "" {
		if err := os.MkdirAll(p.Dir, 0o700); err != nil {
			log.Error(ctx, err, "metrics: nothing can be kept on disk")
			p.Dir = ""
		}
	}
	p.wake = make(chan struct{}, 1)
	done := make(chan struct{})
	go func() { defer close(done); p.send(ctx) }()
	t := time.NewTicker(p.Every)
	defer t.Stop()
	for {
		at := time.Now()
		var b Batch
		if p.Collect != nil {
			p.Collect(ctx, &b)
		}
		if !p.Only {
			b.Live()
		}
		if ctx.Err() == nil && b.Len() > 0 {
			var body bytes.Buffer
			z := gzip.NewWriter(&body)
			_, _ = z.Write(b.Text(at))
			_ = z.Close()
			p.add(ctx, item{at.UnixMilli(), body.Bytes()})
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			<-done
			p.mu.Lock()
			p.spill(context.WithoutCancel(ctx), 0)
			p.mu.Unlock()
			return
		}
	}
}

func (p *Pusher) add(ctx context.Context, it item) {
	p.mu.Lock()
	p.queue = append(p.queue, it)
	if p.Dir != "" {
		p.spill(ctx, inMemory)
	} else if most := int(time.Hour / p.Every); len(p.queue) > most {
		p.queue = slices.Delete(p.queue, 0, len(p.queue)-most)
	}
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// spill moves all but the newest keep batches to disk, and drops the
// oldest files past MaxBytes.
func (p *Pusher) spill(ctx context.Context, keep int) {
	if p.Dir == "" || len(p.queue) <= keep {
		return
	}
	n := len(p.queue) - keep
	for _, it := range p.queue[:n] {
		path := filepath.Join(p.Dir, fmt.Sprintf("%015d.gz", it.at))
		if err := os.WriteFile(path+".new", it.body, 0o600); err != nil {
			log.Error(ctx, err, "metrics: a batch cannot be kept on disk and is lost")
			_ = os.Remove(path + ".new")
			continue
		}
		_ = os.Rename(path+".new", path)
	}
	p.queue = slices.Delete(p.queue, 0, n)
	names := p.files()
	var size int64
	for i := len(names) - 1; i >= 0; i-- {
		if st, err := os.Stat(names[i]); err == nil {
			if size += st.Size(); size > p.MaxBytes {
				_ = os.Remove(names[i])
			}
		}
	}
}

// files are the batches on disk, the oldest first.
func (p *Pusher) files() []string {
	if p.Dir == "" {
		return nil
	}
	names, _ := filepath.Glob(filepath.Join(p.Dir, "*.gz"))
	slices.Sort(names)
	return names
}

// next is the oldest batch waiting, and how to forget it.
func (p *Pusher) next() ([]byte, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.files() {
		if body, err := os.ReadFile(f); err == nil {
			return body, func() { _ = os.Remove(f) }
		}
	}
	if len(p.queue) == 0 {
		return nil, nil
	}
	it := p.queue[0]
	return it.body, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		// it may have gone to disk meanwhile, or been dropped
		if len(p.queue) > 0 && p.queue[0].at == it.at {
			p.queue = p.queue[1:]
		} else if p.Dir != "" {
			_ = os.Remove(filepath.Join(p.Dir, fmt.Sprintf("%015d.gz", it.at)))
		}
	}
}

func (p *Pusher) send(ctx context.Context) {
	wait, failing := p.Retry, false
	for ctx.Err() == nil {
		body, forget := p.next()
		if body == nil {
			if failing {
				failing = false
				log.Info(ctx, "metrics: the monitoring store takes them again, and has what waited")
			}
			select {
			case <-p.wake:
			case <-ctx.Done():
			}
			continue
		}
		status, text, err := p.Send(ctx, body)
		switch {
		case ctx.Err() != nil:
			return
		case err == nil && status < 300:
			forget()
			wait = p.Retry
			continue
		case err == nil && (status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge):
			log.Warn(ctx, "metrics: a batch was refused and is dropped: %d %s", status, strings.TrimSpace(text))
			forget()
			continue
		case err == nil:
			err = log.With("status", strconv.Itoa(status)).Errorf("%s", strings.TrimSpace(text))
		}
		if !failing {
			failing = true
			log.Warn(ctx, "metrics: they cannot be sent and wait here until they can: %v", err)
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
		}
		wait = min(2*wait, 30*p.Retry)
	}
}
