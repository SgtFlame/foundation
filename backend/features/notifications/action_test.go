package notifications_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

// A notification may carry one button: a command of the app that sent it
// (forge 49c-2), kept on the record for the bell to send as its recipient.
func TestActionButton(t *testing.T) {
	f := setup(t)
	app := features.ServiceArgs{Ctx: user(1).Ctx, Principal: features.AppPrincipal(features.LocalTenantID, "assignments")}
	n := notifications.Notification{Recipients: []string{"7"}, Kind: "step", Title: "A step for you", Key: "assignments:a1-k1:step",
		Action: &notifications.Button{Title: "Done", Command: "assignments.person.done", Target: "a1-k1", Args: json.RawMessage(`{"outcome":"done"}`)}}
	ids, fail := notifications.Notify(app, f.deps, n)
	if fail != nil || len(ids) != 1 {
		t.Fatalf("notify: %v %v", ids, fail)
	}
	time.Sleep(50 * time.Millisecond)
	var res struct {
		Records []struct {
			Action struct {
				Title   string `json:"title"`
				Command string `json:"command"`
				Target  string `json:"target"`
			} `json:"action"`
		} `json:"records"`
	}
	f.once(user(7), notifications.MineQuery, map[string]any{}, &res)
	if len(res.Records) != 1 || res.Records[0].Action.Command != "assignments.person.done" || res.Records[0].Action.Target != "a1-k1" {
		t.Fatalf("the action is not kept: %+v", res.Records)
	}
	// Another app's command is refused
	n.Key, n.Action = "assignments:a1-k1:other", &notifications.Button{Title: "Go", Command: "tasks.task.complete"}
	if _, fail := notifications.Notify(app, f.deps, n); fail == nil {
		t.Error("an action named another app's command")
	}
}

// A tenant whose notification type was published before a field was added
// gets the field on the next notification (forge 49c-2).
func TestEnsureAddsNewFields(t *testing.T) {
	f := setup(t)
	svc := features.ServiceArgs{Ctx: user(1).Ctx, Principal: features.ServicePrincipal(features.LocalTenantID)}
	var e map[string]any
	_ = json.Unmarshal(notifications.EntityJSON(), &e)
	fields := []any{}
	for _, x := range e["fields"].([]any) {
		if x.(map[string]any)["id"] != "action" {
			fields = append(fields, x)
		}
	}
	e["fields"] = fields
	raw, _ := json.Marshal(map[string]any{"entity": e})
	if res := f.b.Execute(bus.Request{ServiceArgs: svc, ID: "old-import", Type: "entity.import", Target: notifications.Entity, Args: raw}); res.Common.Code >= 300 {
		t.Fatal(res.Common.Message)
	}
	raw, _ = json.Marshal(map[string]any{"rev": 1})
	if res := f.b.Execute(bus.Request{ServiceArgs: svc, ID: "old-publish", Type: "entity.publish", Target: notifications.Entity, Args: raw}); res.Common.Code >= 300 {
		t.Fatal(res.Common.Message)
	}
	app := features.ServiceArgs{Ctx: user(1).Ctx, Principal: features.AppPrincipal(features.LocalTenantID, "assignments")}
	n := notifications.Notification{Recipients: []string{"7"}, Title: "A step for you", Key: "k",
		Action: &notifications.Button{Title: "Done", Command: "assignments.person.done"}}
	if _, fail := notifications.Notify(app, f.deps, n); fail != nil {
		t.Fatalf("notify on an older type: %s", fail.Message)
	}
	v, ok, _ := f.deps.Projections.Get(user(1).Ctx, features.LocalTenantID, entities.PublishedProjector, "entity."+notifications.Entity)
	if !ok || !json.Valid(v.Value) || !containsField(v.Value, "action") {
		t.Fatalf("the published type has no action field: %s", v.Value)
	}
}

func containsField(raw []byte, id string) bool {
	var e struct {
		Fields []struct {
			ID string `json:"id"`
		} `json:"fields"`
	}
	_ = json.Unmarshal(raw, &e)
	for _, f := range e.Fields {
		if f.ID == id {
			return true
		}
	}
	return false
}
