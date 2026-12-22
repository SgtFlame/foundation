// Package metrics is the one way to measure (forge 72a-2,
// documentation/Monitoring.md), as logging is the one way to log. A metric
// is declared once, at package level, with a description for people and
// for a model:
//
//	var folds = metrics.Counter("axiom_projector_folds_total", "Events folded.", "projector", "tenant")
//	folds.Inc(id, tenant)
//
// A name or label outside the rules (Check) panics there, so the first test
// of the package that declares it fails.
package metrics

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	vm "github.com/VictoriaMetrics/metrics"
)

// Labels are the only labels a metric may have. Each has few values, known
// beforehand: never a user, a record, a trace, a file's name, an address
// or an error's text.
var Labels = []string{
	"machine",  // set by the gate, never by who sends
	"instance", // which process, set by the process as it sends
	"container", "mount", "device", "unit", "site", "database", "table",
	"tenant", "route", "command", "query", "projector", "queue", "type", "model", "status", "outcome",
	"server", "account", "consumer", "service", "operation",
	"app", "feature", "source", "version",
}

// Kinds of metric.
const (
	KindCounter   = "counter"
	KindGauge     = "gauge"
	KindHistogram = "histogram"
)

// Desc describes a metric.
type Desc struct {
	Name   string   `json:"name"`
	Help   string   `json:"help"`
	Kind   string   `json:"kind"`
	Unit   string   `json:"unit,omitempty"` // seconds or bytes, from the name
	Labels []string `json:"labels,omitempty"`
}

// MaxSets is how many sets of label values one metric keeps; what comes
// after them counts under "other".
const MaxSets = 2000

var (
	mu       sync.Mutex
	declared = map[string]Desc{}
	live     = vm.NewSet()

	name = regexp.MustCompile(`^axiom(_[a-z0-9]+)+$`)
)

// Check says what is wrong with a declaration.
func Check(d Desc) error {
	switch {
	case !name.MatchString(d.Name):
		return fmt.Errorf("the metric %q is not named axiom_<area>_<what>_<unit>", d.Name)
	case (d.Kind == KindCounter) != strings.HasSuffix(d.Name, "_total"):
		return fmt.Errorf("the metric %s: counters, and only they, end in _total", d.Name)
	case d.Kind == KindHistogram && d.Unit == "":
		return fmt.Errorf("the metric %s: a histogram's name ends in its unit, _seconds or _bytes", d.Name)
	case !strings.HasSuffix(d.Help, ".") || len(d.Help) < 10:
		return fmt.Errorf("the metric %s needs a description, a sentence", d.Name)
	}
	for i, l := range d.Labels {
		if !slices.Contains(Labels, l) || l == "machine" || l == "instance" {
			return fmt.Errorf("the metric %s: the label %q is not one of metrics.Labels a metric may set", d.Name, l)
		}
		if slices.Contains(d.Labels[:i], l) {
			return fmt.Errorf("the metric %s has the label %s twice", d.Name, l)
		}
	}
	return nil
}

func declare(kind, name, help string, labels []string) Desc {
	d := Desc{Name: name, Help: help, Kind: kind, Labels: labels}
	base := strings.TrimSuffix(name, "_total")
	for _, u := range []string{"seconds", "bytes"} {
		if strings.HasSuffix(base, "_"+u) {
			d.Unit = u
		}
	}
	if err := Check(d); err != nil {
		panic(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if _, ok := declared[name]; ok {
		panic(fmt.Sprintf("the metric %s is declared twice", name))
	}
	declared[name] = d
	return d
}

// Catalog is every metric this program declares, by name.
func Catalog() []Desc {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Desc, 0, len(declared))
	for _, d := range declared {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Desc) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// series is a metric's name with its label values, as it is written.
func (d Desc) series(values []string) string {
	if len(values) != len(d.Labels) {
		panic(fmt.Sprintf("the metric %s has the labels %v, not %d values", d.Name, d.Labels, len(values)))
	}
	if len(values) == 0 {
		return d.Name
	}
	var b strings.Builder
	b.WriteString(d.Name)
	for i, l := range d.Labels {
		b.WriteByte("{,"[min(i, 1)])
		b.WriteString(l)
		b.WriteByte('=')
		b.WriteString(strconv.Quote(strings.ToValidUTF8(values[i], "?")))
	}
	b.WriteByte('}')
	return b.String()
}

// sets keeps a live metric's series by their label values.
type sets[T any] struct {
	d    Desc
	make func(series string) T
	mu   sync.RWMutex
	by   map[string]T
}

func (s *sets[T]) of(values []string) T {
	key := ""
	switch len(values) {
	case 0:
	case 1:
		key = values[0]
	default:
		key = strings.Join(values, "\x00")
	}
	s.mu.RLock()
	x, ok := s.by[key]
	s.mu.RUnlock()
	if ok {
		return x
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if x, ok := s.by[key]; ok {
		return x
	}
	if len(s.by) >= MaxSets {
		values = slices.Repeat([]string{"other"}, len(values))
		key = strings.Join(values, "\x00")
		if x, ok := s.by[key]; ok {
			return x
		}
	}
	x = s.make(s.d.series(values))
	if s.by == nil {
		s.by = map[string]T{}
	}
	s.by[key] = x
	return x
}

// CounterVec counts what happens in this program.
type CounterVec struct{ s sets[*vm.FloatCounter] }

// Counter declares a counter.
func Counter(name, help string, labels ...string) *CounterVec {
	return &CounterVec{sets[*vm.FloatCounter]{d: declare(KindCounter, name, help, labels), make: live.NewFloatCounter}}
}

// Inc adds one, for the label values in the declaration's order.
func (c *CounterVec) Inc(values ...string) { c.s.of(values).Add(1) }

// Add adds n, which is never negative.
func (c *CounterVec) Add(n float64, values ...string) { c.s.of(values).Add(n) }

// GaugeVec is a figure of this program that goes up and down.
type GaugeVec struct{ s sets[*vm.Gauge] }

// Gauge declares a gauge.
func Gauge(name, help string, labels ...string) *GaugeVec {
	return &GaugeVec{sets[*vm.Gauge]{d: declare(KindGauge, name, help, labels), make: func(s string) *vm.Gauge { return live.NewGauge(s, nil) }}}
}

func (g *GaugeVec) Set(v float64, values ...string) { g.s.of(values).Set(v) }
func (g *GaugeVec) Add(n float64, values ...string) { g.s.of(values).Add(n) }

// HistogramVec keeps how often each size of a value was seen, in buckets
// it chooses itself and stores only when used.
type HistogramVec struct{ s sets[*vm.Histogram] }

// Histogram declares a histogram; its name ends in _seconds or _bytes.
func Histogram(name, help string, labels ...string) *HistogramVec {
	return &HistogramVec{sets[*vm.Histogram]{d: declare(KindHistogram, name, help, labels), make: live.NewHistogram}}
}

func (h *HistogramVec) Observe(v float64, values ...string) { h.s.of(values).Update(v) }

// Since observes the seconds since t.
func (h *HistogramVec) Since(t time.Time, values ...string) {
	h.Observe(time.Since(t).Seconds(), values...)
}

// Reading is a figure read from elsewhere (the machine, a database) each
// time it is sent, rather than kept here: a collector puts it in a Batch.
type Reading struct{ d Desc }

// Read declares a reading: a counter when its name ends in _total, else a
// gauge.
func Read(name, help string, labels ...string) Reading {
	kind := KindGauge
	if strings.HasSuffix(name, "_total") {
		kind = KindCounter
	}
	return Reading{declare(kind, name, help, labels)}
}

// Batch is samples taken at one moment, in Prometheus' text format. The
// zero Batch is empty.
type Batch struct {
	buf bytes.Buffer
	n   int
}

// Put adds a reading, for the label values in its declaration's order.
func (b *Batch) Put(r Reading, v float64, values ...string) {
	b.buf.WriteString(r.d.series(values))
	b.buf.WriteByte(' ')
	b.buf.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
	b.buf.WriteByte('\n')
	b.n++
}

// Bool adds a reading that is 1 or 0.
func (b *Batch) Bool(r Reading, v bool, values ...string) {
	n := 0.0
	if v {
		n = 1
	}
	b.Put(r, n, values...)
}

// Append adds another batch's samples.
func (b *Batch) Append(o *Batch) {
	b.buf.Write(o.buf.Bytes())
	b.n += o.n
}

// Live adds what this program's own metrics are now.
func (b *Batch) Live() {
	from := b.buf.Len()
	live.WritePrometheus(&b.buf)
	b.n += bytes.Count(b.buf.Bytes()[from:], []byte("\n"))
}

// Len is how many samples it holds.
func (b *Batch) Len() int { return b.n }

// Text is the samples, each with the time they were taken.
func (b *Batch) Text(at time.Time) []byte {
	stamp := " " + strconv.FormatInt(at.UnixMilli(), 10) + "\n"
	return bytes.ReplaceAll(b.buf.Bytes(), []byte("\n"), []byte(stamp))
}
