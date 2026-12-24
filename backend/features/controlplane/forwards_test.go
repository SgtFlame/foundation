package controlplane_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/controlplane/controlplanetest"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/hostd"
)

// TestForwardRecords (forge 23g-2): a forward's record is in its host's
// desired state while it is on, and what the host says of it comes back on
// the record, without how many connections it has.
func TestForwardRecords(t *testing.T) {
	ctx := context.Background()
	s := newStack(t)
	host := s.create(controlplane.EntityHost, map[string]any{"name": "vm1"})
	inst := s.create(controlplane.EntityInstance, map[string]any{"name": "mail", "host": host})
	id := s.create(controlplane.EntityForward, map[string]any{"host": host, "port": 993, "instance": inst, "targetPort": 1993, "clientAddress": true, "allowFrom": []string{"10.0.0.0/8"}})
	ht := ctl.Target{Kind: ctl.KindHost, ID: host}
	fake := &controlplanetest.FakeDaemon{C: s.ctl, Target: ht}
	if err := fake.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer fake.Stop()
	desired := func() []hostd.Forward {
		raw, _, _ := s.ctl.Desired(ctx, ht)
		var d hostd.Desired
		_ = json.Unmarshal(raw, &d)
		return d.Forwards
	}
	until(t, "the host is told of the forward", func() bool { return len(desired()) == 1 })
	if f := desired()[0]; f.ID != id || f.Port != 993 || f.Mode != "tcp" || f.Instance != inst || f.TargetPort != 1993 || !f.ProxyHeader || len(f.AllowFrom) != 1 {
		t.Fatalf("desired %+v", f)
	}
	says := func(state string, n int) {
		if err := fake.SetFacts(ctx, map[string]any{"os": "x", "forwards": map[string]any{id: hostd.ForwardState{State: state, Message: "about " + state, Connections: n}, "gone": hostd.ForwardState{State: state}}}); err != nil {
			t.Fatal(err)
		}
	}
	state := func(want string) {
		t.Helper()
		until(t, "the forward is "+want, func() bool { return s.field(controlplane.EntityForward, id, "state") == `"`+want+`"` })
	}
	says("failed", 0)
	state("failed")
	if m := s.field(controlplane.EntityForward, id, "message"); m != `"about failed"` {
		t.Fatal(m)
	}
	says("listening", 4)
	state("listening")
	if f := s.field(controlplane.EntityHost, host, "facts"); f != `{"os":"x"}` {
		t.Fatalf("the host's facts keep the forwards: %s", f)
	}
	// Turned off and on between two reports: the same words again are not
	// news, and still count
	s.set(controlplane.EntityForward, id, map[string]any{"enabled": false, "state": controlplane.ForwardOff})
	until(t, "it is no longer forwarded", func() bool { return len(desired()) == 0 })
	state("off")
	s.set(controlplane.EntityForward, id, map[string]any{"enabled": true, "state": controlplane.ForwardWaiting})
	state("listening")
}
