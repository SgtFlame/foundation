// Package collect reads the figures of a machine and of what runs on it
// (forge 72a-2, documentation/Monitoring.md), for axiomd to send to the
// monitoring gate. Each collector finds out by itself whether its subject
// is here, so the same daemon needs no configuration on the host, beside
// PostgreSQL or beside Vault.
package collect

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

var log = logging.In("axiomd").Tags("collect")

var collectErrors = metrics.Counter("axiom_collect_errors_total", "Times a collector could not read its figures, by collector.", "type")

// Limit is how long a collection waits for its collectors. A slower one
// goes on, and its figures come with a later batch.
const Limit = 5 * time.Second

// Machine is what the collectors read.
type Machine struct {
	// Host tells the host itself from a container on it, whose processor,
	// memory and disk the host reports.
	Host bool
	// Containers gives LXD's metrics on a host (lxd.Client.Metrics).
	Containers func(ctx context.Context) (string, error)
	// Health is each unit's by its own checks, when desired state names
	// units (agent.Health): "up", or what is wrong.
	Health func(ctx context.Context) map[string]string

	// Root is put before every path, and Run runs a program: for tests.
	Root string
	Run  func(ctx context.Context, name string, args ...string) (string, error)
	// Postgres is how to connect to it, but for the database's name.
	Postgres string

	mu   sync.Mutex
	jobs []*job
	// following is whether nginx's requests are being counted.
	following bool
}

// job is one collector and what it last read.
type job struct {
	name string
	// every is how old its figures may be; zero reads them each time.
	every time.Duration
	run   func(ctx context.Context, b *metrics.Batch) error

	busy   bool
	failed bool
	at     time.Time
	last   *metrics.Batch
}

func (m *Machine) path(p string) string { return filepath.Join("/", m.Root, p) }

func (m *Machine) here(p string) bool {
	_, err := os.Stat(m.path(p))
	return err == nil
}

func (m *Machine) read(p string) (string, error) {
	raw, err := os.ReadFile(m.path(p))
	return string(raw), err
}

func (m *Machine) start() {
	if m.Run == nil {
		m.Run = run
	}
	if m.Postgres == "" {
		m.Postgres = "host=/var/run/postgresql user=axiomd connect_timeout=4"
	}
	if m.Host {
		m.jobs = append(m.jobs,
			&job{name: "machine", run: m.machine},
			&job{name: "backups", run: m.backups},
			&job{name: "certificates", every: 10 * time.Minute, run: m.certificates})
		if m.Containers != nil {
			m.jobs = append(m.jobs, &job{name: "containers", run: m.containers})
		}
	}
	pg := &postgres{m: m}
	m.jobs = append(m.jobs,
		&job{name: "units", run: m.units},
		&job{name: "packages", every: 6 * time.Hour, run: m.packages},
		&job{name: "nginx", run: m.nginx},
		&job{name: "vault", run: m.vault},
		&job{name: "stores", run: m.stores},
		&job{name: "postgres", run: pg.activity},
		&job{name: "postgresTables", every: 5 * time.Minute, run: pg.tables})
}

// Collect adds every collector's figures. One that fails is counted and
// said once, and never keeps the others back.
func (m *Machine) Collect(ctx context.Context, b *metrics.Batch) {
	m.mu.Lock()
	if m.jobs == nil {
		m.start()
	}
	jobs := m.jobs
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, j := range jobs {
		m.mu.Lock()
		due := !j.busy && (j.at.IsZero() || time.Since(j.at) >= j.every)
		stuck := j.busy
		if due {
			j.busy = true
		}
		m.mu.Unlock()
		if stuck {
			collectErrors.Inc(j.name)
			continue
		}
		if !due {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.do(context.WithoutCancel(ctx), j)
		}()
	}
	all := make(chan struct{})
	go func() { wg.Wait(); close(all) }()
	select {
	case <-all:
	case <-time.After(Limit):
	case <-ctx.Done():
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range jobs {
		// Figures read rarely are sent each time, or their line would have
		// holes; the others only when just read, or a stopped program's
		// would seem to go on.
		if j.last != nil {
			b.Append(j.last)
			if j.every == 0 {
				j.last = nil
			}
		}
	}
}

func (m *Machine) do(ctx context.Context, j *job) {
	ctx, stop := context.WithTimeout(ctx, max(Limit, min(j.every, time.Minute)))
	defer stop()
	var b metrics.Batch
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				metrics.Panicked(ctx, "collector", j.name, r)
				err = fmt.Errorf("%v", r)
			}
		}()
		return j.run(ctx, &b)
	}()
	m.mu.Lock()
	defer m.mu.Unlock()
	j.busy, j.at, j.last = false, time.Now(), &b
	if err != nil {
		collectErrors.Inc(j.name)
		if !j.failed {
			log.Warn(ctx, "axiomd: the figures of %s cannot all be read: %v", j.name, err)
		}
	} else if j.failed {
		log.Info(ctx, "axiomd: the figures of %s can be read again", j.name)
	}
	j.failed = err != nil
}

func number(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v, err == nil
}

// errs joins what went wrong with several files.
type errs []error

func (e *errs) add(err error) {
	if err != nil {
		*e = append(*e, err)
	}
}
func (e errs) err() error { return errors.Join(e...) }
