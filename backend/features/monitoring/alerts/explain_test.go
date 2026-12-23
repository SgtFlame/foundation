package alerts

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// Urgent alerts are explained by themselves only where that is on, once
// each, and at most four an hour; what opened before it was on is left.
func TestUrgentOnesAreExplained(t *testing.T) {
	f := setup(t)
	on, asked, mu := false, []string{}, sync.Mutex{}
	explain := &Explainer{
		On: func(context.Context) bool { return on },
		Ask: func(_ context.Context, id string) error {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, id)
			return nil
		},
	}
	f.e.Deps.Explain = explain
	for i := range 6 {
		f.store.set(fmt.Sprintf("m%d", i+1), from(f.at, 95))
	}
	f.run(4 * time.Minute)
	if len(f.alerts()) != 6 || len(asked) != 0 {
		t.Fatalf("%d alerts, asked for %v while it is off", len(f.alerts()), asked)
	}
	on = true
	f.run(2 * time.Minute)
	equal(t, explainsAnHour, len(asked), "asked at first")
	slices.Sort(asked)
	equal(t, explainsAnHour, len(slices.Compact(asked)), "each once")
	done := 0
	for _, a := range f.alerts() {
		if a.ExplainAskedAt != nil {
			done++
		}
	}
	equal(t, explainsAnHour, done, "marked as asked")
	f.run(20 * time.Minute)
	equal(t, explainsAnHour, len(asked), "asked in the hour")
}
