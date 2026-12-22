package daemon

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/maintenance"
	"github.com/nats-io/nats.go/jetstream"
)

// TestNotify: an enrolled host's credentials announce a pause and its end
// on CTL; an instance's daemon may not.
func TestNotify(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	e := setup(t)
	host := e.enrolled(t, ctl.Target{Kind: ctl.KindHost, ID: "h1"})
	if err := Notify(ctx, host, maintenance.Notice{Reason: "backup", StartsAt: time.Now().Add(time.Minute), ExpectedSeconds: 5}); err != nil {
		t.Fatal(err)
	}
	if err := ClearNotice(ctx, host); err != nil {
		t.Fatal(err)
	}
	if err := Notify(ctx, host, maintenance.Notice{Reason: "party", StartsAt: time.Now(), ExpectedSeconds: 5}); err == nil {
		t.Fatal("an unknown reason was announced")
	}
	inst := e.enrolled(t, ctl.Target{Kind: ctl.KindInstance, ID: "i1"})
	if err := ClearNotice(ctx, inst); err == nil {
		t.Fatal("an instance's daemon spoke for the deployment")
	}
	cons, err := e.ctl.JS.CreateConsumer(ctx, ctl.StreamName, jetstream.ConsumerConfig{FilterSubject: "ctl.evt.>"})
	if err != nil {
		t.Fatal(err)
	}
	for i, announced := range []bool{true, false} {
		m, err := cons.Next()
		if err != nil {
			t.Fatal(err)
		}
		var ev ctl.Event
		_ = json.Unmarshal(m.Data(), &ev)
		if ev.Kind != ctl.EventNotice || ev.Target.Key() != "host.h1" || (len(ev.Data) > 0) != announced {
			t.Fatalf("event %d: %+v", i, ev)
		}
	}
}
