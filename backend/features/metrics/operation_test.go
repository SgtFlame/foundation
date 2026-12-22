package metrics

import (
	"testing"
	"time"
)

var work = Operation("axiom_test_work", "Pieces of work done by a test", "command")

// Measuring must cost next to nothing beside what it measures: under a
// microsecond.
func BenchmarkOperation(b *testing.B) {
	start := time.Now()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			work.Done(start, 42, "ok", "task.create")
		}
	})
}

func TestOperationIsCheap(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	// The fastest of several, so a busy machine does not fail it
	best := time.Hour
	for range 5 {
		start := time.Now()
		for range 20000 {
			work.Done(start, 42, "ok", "task.create")
		}
		best = min(best, time.Since(start)/20000)
	}
	if best > 3*time.Microsecond {
		t.Errorf("measuring takes %s", best)
	}
}
