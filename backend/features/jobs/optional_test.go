package jobs_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/manifests"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

// publishApp publishes the draft of app id as its next version.
func (f *fixture) publishApp(id string, version int) {
	f.t.Helper()
	var d manifests.Draft
	seq := f.ok("app.setInfo", id, map[string]any{"description": id}).Seq
	_ = json.Unmarshal(f.wait(manifests.DraftProjector, "app."+id, seq).Value, &d)
	res := f.ok("app.publish", id, map[string]any{"rev": d.Rev})
	f.wait(manifests.VersionProjector, "appVersion."+apps.VersionID(id, version), res.Seq)
}

func (f *fixture) lifecycleOf(typ, id string) {
	f.t.Helper()
	res := f.ok(typ, id, map[string]any{})
	f.wait(installs.Projector, "appInstall."+id, res.Seq)
}

// triggerConsumers are the trg_ consumers on the tenant's rec stream.
func (f *fixture) triggerConsumers() []string {
	s, err := f.p.JetStream().Stream(context.Background(), "EVT_1_rec")
	if err != nil {
		return nil
	}
	var out []string
	names := s.ConsumerNames(context.Background())
	for n := range names.Name() {
		if strings.HasPrefix(n, "trg_") {
			out = append(out, n)
		}
	}
	return out
}

// An app that uses another only when it is installed (forge 40g) installs
// without it; its trigger on the other app's records starts when that app
// is installed and stops when it is uninstalled.
func TestOptionalAppTrigger(t *testing.T) {
	f := setup(t, fast)
	// Pins, published but not installed
	f.ok("entity.create", "pin", map[string]any{"name": "Pin", "owner": "app:pins", "fields": []map[string]any{{"name": "text", "type": "text"}}})
	res := f.ok("entity.publish", "pin", map[string]any{"rev": 1})
	f.wait(entities.PublishedProjector, "entity.pin", res.Seq)
	f.ok("app.create", "", map[string]any{"name": "Pins"})
	f.ok("app.addEntity", "pins", map[string]any{"entity": "pin"})
	f.ok("app.addRole", "pins", map[string]any{"id": "member", "actions": []string{"entity:pin.*"}})
	f.publishApp("pins", 1)

	// Notes uses Pins when installed: its trigger watches pins
	f.ok("app.create", "", map[string]any{"name": "Notes"})
	f.ok("app.setInfo", "notes", map[string]any{"requires": map[string]any{"optionalApps": []string{"pins"}}})
	f.ok("app.addEntity", "notes", map[string]any{"entity": "pin"})
	f.ok("app.addRole", "notes", map[string]any{"id": "reader", "actions": []string{"entity:pin.read"}})
	f.publishGraph("notes-pinned", map[string]any{"name": "On pinned", "kind": livenodes.KindTrigger, "owner": "app:notes",
		"nodes": []any{node("event", "records.onChanged", map[string]any{"entity": "pin", "events": []string{"created"}}), node("hit", "test.hit", map[string]any{"name": "pinned"})},
		"edges": edges("event.then -> hit.then", "event.record -> hit.value"),
	})
	f.ok("app.addTrigger", "notes", map[string]any{"id": "pinned", "graph": "notes-pinned"})
	f.publishApp("notes", 1)
	var v apps.Version
	_ = json.Unmarshal(f.wait(manifests.VersionProjector, "appVersion."+apps.VersionID("notes", 1), 0).Value, &v)
	if got := v.TriggerNeeds("pinned"); len(got) != 1 || got[0] != "pins" {
		t.Fatalf("the trigger's needs: %v (required %v)", got, v.Required)
	}

	f.lifecycleOf("app.install", "notes") // without Pins
	f.start("a", time.Second)
	time.Sleep(800 * time.Millisecond)
	if c := f.triggerConsumers(); len(c) != 0 {
		t.Fatalf("a trigger started without its optional app: %v", c)
	}

	f.lifecycleOf("app.install", "pins")
	deadline := time.Now().Add(5 * time.Second)
	for len(f.triggerConsumers()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("installing Pins did not start Notes' trigger")
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.ok("record.create", "p1", map[string]any{"entity": "pin", "values": map[string]any{"text": "first"}})
	f.hits.wait(t, "pinned", 1, 5*time.Second)

	f.lifecycleOf("app.uninstall", "pins")
	deadline = time.Now().Add(5 * time.Second)
	for len(f.triggerConsumers()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("uninstalling Pins left %v", f.triggerConsumers())
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.ok("record.create", "p2", map[string]any{"entity": "pin", "values": map[string]any{"text": "second"}})
	time.Sleep(1200 * time.Millisecond)
	if n := len(f.hits.named("pinned")); n != 1 {
		t.Errorf("%d runs, want 1", n)
	}

	// Installed again: the trigger runs on new pins, and not on the one
	// made while Pins was missing
	time.Sleep(10 * time.Millisecond)
	f.lifecycleOf("app.install", "pins")
	deadline = time.Now().Add(5 * time.Second)
	for len(f.triggerConsumers()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("installing Pins again did not start Notes' trigger")
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.ok("record.create", "p3", map[string]any{"entity": "pin", "values": map[string]any{"text": "third"}})
	f.hits.wait(t, "pinned", 2, 5*time.Second)
	time.Sleep(800 * time.Millisecond)
	if n := len(f.hits.named("pinned")); n != 2 {
		t.Errorf("%d runs after installing Pins again, want 2 (the pin made while it was missing replayed?)", n)
	}
}
