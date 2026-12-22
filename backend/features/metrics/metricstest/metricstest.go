// Package metricstest reads this process's own figures in tests.
package metricstest

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// Figures are this process's figures at one moment, by series.
type Figures map[string]float64

// Read reads them.
func Read(t testing.TB) Figures {
	t.Helper()
	var b metrics.Batch
	b.Live()
	out := Figures{}
	for _, l := range strings.Split(strings.TrimSpace(string(b.Text(time.UnixMilli(0)))), "\n") {
		l = strings.TrimSuffix(l, " 0")
		if i := strings.LastIndexByte(l, ' '); i > 0 {
			v, err := strconv.ParseFloat(l[i+1:], 64)
			if err != nil {
				t.Fatalf("%q: %v", l, err)
			}
			out[l[:i]] = v
		}
	}
	return out
}

// Since is how much a series grew since before was read.
func (now Figures) Since(before Figures, series string) float64 { return now[series] - before[series] }

// Series counts a metric's series.
func (now Figures) Series(name string) int {
	n := 0
	for s := range now {
		if strings.HasPrefix(s, name+"{") || s == name {
			n++
		}
	}
	return n
}
