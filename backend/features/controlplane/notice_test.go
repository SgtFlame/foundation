package controlplane_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/maintenance"
)

// TestNoticeKept: what a host says of a pause is kept for everyone; what
// an instance says, and a notice that cannot be shown, is not.
func TestNoticeKept(t *testing.T) {
	s := newStack(t)
	ctx := context.Background()
	kept := func() string {
		kv, err := s.p.JetStream().KeyValue(ctx, maintenance.Bucket)
		if err != nil {
			return ""
		}
		e, err := kv.Get(ctx, "notice")
		if err != nil {
			return ""
		}
		var k struct {
			Notice *maintenance.Notice `json:"notice"`
		}
		_ = json.Unmarshal(e.Value(), &k)
		if k.Notice == nil {
			return "none"
		}
		return k.Notice.ID
	}
	at := time.Now().UTC()
	say := func(kind, id, reason string) {
		t.Helper()
		at = at.Add(time.Millisecond)
		e := ctl.Event{Request: "notice-" + id, Kind: ctl.EventNotice, Target: ctl.Target{Kind: kind, ID: "x"}, At: at}
		if reason != "" {
			e.Data, _ = json.Marshal(maintenance.Notice{ID: id, Reason: reason, StartsAt: at.Add(time.Minute), ExpectedSeconds: 5})
		}
		if err := s.ctl.Report(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	say(ctl.KindInstance, "a", "backup")
	say(ctl.KindHost, "b", "party")
	say(ctl.KindHost, "c", "backup")
	until(t, "the host's notice is kept", func() bool { k := kept(); return k == "c" })
	say(ctl.KindHost, "d", "")
	until(t, "it is cleared", func() bool { return kept() == "none" })
}
