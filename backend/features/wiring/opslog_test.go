package wiring

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/ops"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
)

// A server that starts folds what every tenant's operation log missed, the
// global one's too, and makes none where there was none (forge 099-060).
func TestOperationLogsGoOn(t *testing.T) {
	mu.Lock()
	kept := features
	features = slices.DeleteFunc(slices.Clone(kept), func(f Feature) bool { return f.Name != "opslog" })
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); features = kept; mu.Unlock() })

	reg := extensions.NewRegistry()
	ops.Contribute(reg)
	js := natsd.StartTest(t).JS()
	before := project.New(js, reg)
	t.Cleanup(before.Close)
	const unread = 7
	tenants := []uint64{foundation.LocalTenantID, foundation.GlobalTenantID, unread}
	for _, id := range tenants {
		if _, err := before.Stream(t.Context(), id, live.AreaDefinitions); err != nil {
			t.Fatal(err)
		}
		if id != unread {
			if err := before.Settle(t.Context(), id, ops.Projector); err != nil {
				t.Fatal(err)
			}
		}
	}
	before.Close()
	time.Sleep(100 * time.Millisecond) // its consumers have stopped
	for _, id := range tenants {
		target := live.Target{Area: live.AreaDefinitions, Type: "prefab", ID: "card"}
		raw, _ := json.Marshal(live.Event{Type: "created", TenantID: id, Target: target, RequestID: "seed", Op: &live.LoggedOp{Command: "prefab.create", Target: "card"}})
		if _, err := js.Publish(t.Context(), target.Subject(id, "created"), raw); err != nil {
			t.Fatal(err)
		}
	}

	after := project.New(js, reg)
	t.Cleanup(after.Close)
	if err := SeedAll(t.Context(), Started{Store: after, Tenants: func() ([]uint64, error) { return tenants, nil }}); err != nil {
		t.Fatal(err)
	}
	for _, id := range tenants {
		c, err := js.Consumer(t.Context(), live.StreamName(id, live.AreaDefinitions), "prj_ops_log")
		if id == unread {
			if err == nil {
				t.Error("a log nobody has read was made")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			info, err := c.Info(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if info.AckFloor.Stream == 1 {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("tenant %d's log was not resumed: %d wait", id, info.NumPending)
			}
		}
	}
}
