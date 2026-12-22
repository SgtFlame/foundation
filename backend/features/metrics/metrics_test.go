package metrics

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	tasks = Counter("axiom_test_tasks_total", "Tasks done in this test.", "type", "outcome")
	open  = Gauge("axiom_test_open", "Tasks open in this test.")
	took  = Histogram("axiom_test_took_seconds", "How long a task took.")
	free  = Read("axiom_test_free_bytes", "Bytes free in this test.", "mount")
	many  = Counter("axiom_test_many_total", "A metric with too many labels.", "route")
)

func TestCheck(t *testing.T) {
	good := "A good description."
	for want, d := range map[string]Desc{
		"is not named":     {Name: "folds", Help: good, Kind: KindGauge},
		"end in _total":    {Name: "axiom_folds", Help: good, Kind: KindCounter},
		"and only they":    {Name: "axiom_folds_total", Help: good, Kind: KindGauge},
		"ends in its unit": {Name: "axiom_fold", Help: good, Kind: KindHistogram},
		"needs a desc":     {Name: "axiom_folds", Kind: KindGauge},
		`label "user"`:     {Name: "axiom_folds", Help: good, Kind: KindGauge, Labels: []string{"user"}},
		`label "machine"`:  {Name: "axiom_folds", Help: good, Kind: KindGauge, Labels: []string{"machine"}},
		"label type twice": {Name: "axiom_folds", Help: good, Kind: KindGauge, Labels: []string{"type", "type"}},
	} {
		if err := Check(d); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, wanted %q", d, err, want)
		}
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a name declared twice did not panic")
			}
		}()
		Counter("axiom_test_tasks_total", good)
	}()
	found := false
	for _, d := range Catalog() {
		found = found || d.Name == "axiom_test_free_bytes" && d.Unit == "bytes" && d.Kind == KindGauge
	}
	if !found {
		t.Error("the catalog lacks a reading")
	}
}

func TestText(t *testing.T) {
	tasks.Inc("a", "ok")
	tasks.Add(2, "a", "ok")
	open.Set(4)
	took.Observe(0.2)
	var b Batch
	b.Put(free, 1<<40, `/a"b`)
	b.Bool(free, true, "/x")
	b.Live()
	got := string(b.Text(time.UnixMilli(1700000000123)))
	for _, want := range []string{
		"axiom_test_free_bytes{mount=\"/a\\\"b\"} 1.099511627776e+12 1700000000123\n",
		"axiom_test_free_bytes{mount=\"/x\"} 1 1700000000123\n",
		"axiom_test_tasks_total{type=\"a\",outcome=\"ok\"} 3 1700000000123\n",
		"axiom_test_open 4 1700000000123\n",
		"axiom_test_took_seconds_count 1 1700000000123\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n"); n != b.Len() {
		t.Errorf("%d lines, Len %d", n, b.Len())
	}
}

func TestTooManySets(t *testing.T) {
	for i := range MaxSets + 50 {
		many.Inc(fmt.Sprint(i))
	}
	if n := len(many.s.by); n != MaxSets+1 {
		t.Errorf("%d sets", n)
	}
	var b Batch
	b.Live()
	if !strings.Contains(b.buf.String(), `axiom_test_many_total{route="other"} 50`) {
		t.Error("the rest is not counted as other")
	}
}

type store struct {
	mu   sync.Mutex
	down bool
	got  []string
}

func (s *store) put(_ context.Context, zipped []byte) (int, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return 0, "", errors.New("away")
	}
	z, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return 400, "not gzip", nil
	}
	raw, _ := io.ReadAll(z)
	s.got = append(s.got, string(raw))
	return 204, "", nil
}

func (s *store) set(down bool) { s.mu.Lock(); s.down = down; s.mu.Unlock() }
func (s *store) batches() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.got...)
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never: " + what)
}

// What is measured while the store is away arrives afterwards, in order
// and with its own times, also after a restart.
func TestAway(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		s := &store{down: true}
		var mu sync.Mutex
		n := 0
		collect := func(_ context.Context, b *Batch) {
			mu.Lock()
			defer mu.Unlock()
			n++
			b.Put(free, float64(n), "/seq")
		}
		taken := func() int { mu.Lock(); defer mu.Unlock(); return n }
		run := func() func() {
			ctx, stop := context.WithCancel(context.Background())
			done := make(chan struct{})
			p := &Pusher{Send: s.put, Collect: collect, Dir: dir, Every: 5 * time.Millisecond, Retry: time.Millisecond}
			go func() { defer close(done); p.Run(ctx) }()
			return func() { stop(); <-done }
		}
		stop := run()
		wait(t, "20 taken", func() bool { return taken() >= 20 })
		if dir != "" {
			stop()
			if files, _ := filepath.Glob(filepath.Join(dir, "*.gz")); len(files) < 19 {
				t.Fatalf("%d batches on disk of %d", len(files), taken())
			}
			stop = run()
		}
		s.set(false)
		wait(t, "all arrived", func() bool { return len(s.batches()) >= 25 })
		stop()
		last := ""
		for i, b := range s.batches() {
			line, _, _ := strings.Cut(b[strings.Index(b, "axiom_test_free"):], "\n")
			f := strings.Fields(line)
			// the batch being taken when the first run stopped is not sent
			if f[1] != fmt.Sprint(i+1) && dir == "" {
				t.Fatalf("batch %d is %s", i, line)
			}
			if f[2] < last {
				t.Fatalf("batch %d is older than the one before", i)
			}
			last = f[2]
		}
	}
}

func TestDiskIsBounded(t *testing.T) {
	dir := t.TempDir()
	p := &Pusher{Dir: dir, MaxBytes: 1000, Every: Every, wake: make(chan struct{}, 1)}
	for i := range 20 {
		p.add(t.Context(), item{int64(i), make([]byte, 300)})
	}
	files := p.files()
	if len(files) != 3 || filepath.Base(files[2]) != "000000000000015.gz" {
		t.Errorf("%v", files)
	}
	if _, err := os.Stat(files[0]); err != nil {
		t.Error(err)
	}
}

func BenchmarkInc(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		tasks.Inc("a", "ok")
	}
}
