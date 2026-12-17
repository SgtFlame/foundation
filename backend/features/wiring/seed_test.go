package wiring

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	foundation "github.com/SgtFlame/foundation/backend/features"
)

// A tenant created after the start gets what SeedTenant gives every tenant,
// once, a failure is tried again at the next change, and Seed runs once.
func TestSeedsTenantsCreatedLater(t *testing.T) {
	mu.Lock()
	kept := features
	features = nil
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); features = kept; mu.Unlock() })

	var m sync.Mutex
	tenants := []uint64{foundation.LocalTenantID, foundation.GlobalTenantID}
	seeds, fail := 0, true
	var got []uint64
	Register(Feature{Name: "b",
		SeedTenant: func(_ context.Context, _ Started, id uint64) error {
			m.Lock()
			defer m.Unlock()
			if id == 7 && fail {
				fail = false
				return errors.New("not yet")
			}
			got = append(got, id)
			return nil
		},
		Seed: func(context.Context, Started) error { seeds++; return nil },
	})
	changed := make(chan struct{})
	s := Started{
		Tenants: func() ([]uint64, error) { m.Lock(); defer m.Unlock(); return slices.Clone(tenants), nil },
		Changed: func(context.Context) (<-chan struct{}, error) { return changed, nil },
	}
	if err := SeedAll(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	m.Lock()
	tenants = append(tenants, 7)
	m.Unlock()
	for range 4 { // each is taken once the one before is done
		select {
		case changed <- struct{}{}:
		case <-time.After(5 * time.Second):
			t.Fatal("the changes are not followed")
		}
	}
	m.Lock()
	defer m.Unlock()
	if !slices.Equal(got, []uint64{foundation.LocalTenantID, 7}) || seeds != 1 {
		t.Fatalf("seeded %v, Seed ran %d times", got, seeds)
	}
}
