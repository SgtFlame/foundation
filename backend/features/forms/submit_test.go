package forms_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/forms"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

type fixture struct {
	t    *testing.T
	p    *project.Projections
	bus  *bus.Bus
	deps *data.Deps
	n    atomic.Int64
}

func args() features.ServiceArgs {
	return features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}
}

func setup(t *testing.T) *fixture {
	reg := extensions.NewRegistry()
	var entityDeps entities.Deps
	var deps data.Deps
	entities.Contribute(reg, func() entities.Deps { return entityDeps })
	data.Contribute(reg, func() data.Deps { return deps })
	forms.Contribute(reg, func() data.Deps { return deps })
	forms.ContributeQueries(reg, func() data.Deps { return deps })
	srv := natsd.StartTest(t)
	p := project.New(srv.JS(), reg)
	t.Cleanup(p.Close)
	f := &fixture{t: t, p: p, bus: bus.New(p)}
	deps = data.Deps{Projections: p, Bus: f.bus}
	f.deps = &deps
	entityDeps = entities.Deps{Projections: p, OnPublish: func(a features.ServiceArgs) error { return data.Follow(a, deps) }}
	// The forms app's types, owned by the tenant here (no install)
	for _, name := range []string{forms.EntityForm, forms.EntityField, forms.EntityTarget, forms.EntitySubmission} {
		file := filepath.Join("app/files/entities", name+".json")
		raw, _ := os.ReadFile(file)
		var e map[string]any
		_ = json.Unmarshal(raw, &e)
		delete(e, "owner")
		id := e["id"].(string)
		f.ok("entity.import", id, map[string]any{"entity": e})
		f.publish(id)
	}
	f.ok("entity.create", "contact", map[string]any{"name": "Contact", "titleField": "name", "fields": []any{
		map[string]any{"name": "email", "type": "text", "required": true},
		map[string]any{"name": "name", "type": "text"},
		map[string]any{"name": "source", "type": "text"},
	}})
	f.publish("contact")
	f.ok("entity.create", "task", map[string]any{"name": "Task", "fields": []any{
		map[string]any{"name": "title", "type": "text", "required": true},
		map[string]any{"name": "contact", "type": "relation", "relation": map[string]any{"entity": "contact"}},
	}})
	f.publish("task")
	return f
}

func (f *fixture) exec(typ, target string, a any) bus.Result {
	raw, _ := json.Marshal(a)
	return f.bus.Execute(bus.Request{ServiceArgs: args(), ID: fmt.Sprintf("c%d", f.n.Add(1)), Type: typ, Target: target, Args: raw})
}

func (f *fixture) ok(typ, target string, a any) bus.Result {
	f.t.Helper()
	res := f.exec(typ, target, a)
	if res.Common.Code >= 300 {
		f.t.Fatalf("%s: %s %+v", typ, res.Common.Message, res.Problems)
	}
	return res
}

func (f *fixture) publish(id string) {
	f.t.Helper()
	res := f.ok("entity.publish", id, map[string]any{"rev": 1})
	if _, err := f.p.WaitFor(context.Background(), features.LocalTenantID, entities.PublishedProjector, "entity."+id, res.Seq, 3*time.Second); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) settle() {
	f.t.Helper()
	if err := f.p.Settle(context.Background(), features.LocalTenantID, data.Projector); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) all(entity string) []data.Record {
	f.t.Helper()
	f.settle()
	res, err := data.Find(args(), *f.deps, data.Query{Entity: entity})
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Records
}

func str(r data.Record, field string) string {
	var s string
	_ = json.Unmarshal(r[field], &s)
	return s
}

// contactForm makes a form making a contact (matched on email) and a task
// linked to it, and publishes it; it returns the form's id and its fields'
// ids by name.
func (f *fixture) contactForm() (string, map[string]string) {
	form := f.ok("record.create", "", map[string]any{"entity": forms.EntityForm, "values": map[string]any{
		"title": "Get in touch", "entity": "contact", "match": "email",
	}}).Target
	ids := map[string]string{}
	field := func(name string, v map[string]any) {
		v["form"] = form
		ids[name] = f.ok("record.create", "", map[string]any{"entity": forms.EntityField, "values": v}).Target
	}
	f.ok("record.create", "", map[string]any{"entity": forms.EntityTarget, "values": map[string]any{
		"form": form, "targetId": "followUp", "entity": "task", "link": "contact",
	}})
	field("email", map[string]any{"kind": "text", "label": "Email", "required": true, "target": map[string]any{"record": "primary", "field": "email"}})
	field("name", map[string]any{"kind": "text", "label": "Name", "target": map[string]any{"record": "primary", "field": "name"}})
	field("source", map[string]any{"kind": "hidden", "fromQuery": "utm_campaign", "target": map[string]any{"record": "primary", "field": "source"}})
	field("ask", map[string]any{"kind": "text", "label": "What can we do?", "required": true, "target": map[string]any{"record": "followUp", "field": "title"}})
	f.settle()
	f.ok(forms.PublishID, form, map[string]any{})
	f.settle()
	return form, ids
}

func byEmail(rs []data.Record) map[string]data.Record {
	out := map[string]data.Record{}
	for _, r := range rs {
		out[str(r, "email")] = r
	}
	return out
}

// One submission makes a contact and a task in one commit; a second with
// the same email updates the contact; a hidden field is filled from the
// link, never from the answers; a refused submission commits nothing.
func TestSubmit(t *testing.T) {
	f := setup(t)
	form, ids := f.contactForm()
	forms_ := f.all(forms.EntityForm)
	if len(forms_) != 1 || str(forms_[0], "token") == "" || str(forms_[0], "publishedBy") != "1" {
		t.Fatalf("publish left %v", forms_)
	}

	f.ok(forms.SubmitID, "", map[string]any{"form": form,
		"answers": map[string]any{ids["email"]: "dana@ledgerly.test", ids["name"]: "Dana", ids["source"]: "forged", ids["ask"]: "Call me"},
		"query":   map[string]any{"utm_campaign": "launch"}})
	contacts := byEmail(f.all("contact"))
	dana := contacts["dana@ledgerly.test"]
	if len(contacts) != 1 || str(dana, "name") != "Dana" || str(dana, "source") != "launch" {
		t.Fatalf("contacts %v", contacts)
	}
	tasks := f.all("task")
	if len(tasks) != 1 || str(tasks[0], "title") != "Call me" || str(tasks[0], "contact") != str(dana, "_id") {
		t.Fatalf("tasks %v", tasks)
	}
	subs := f.all(forms.EntitySubmission)
	if len(subs) != 1 || str(subs[0], "form") != form || str(subs[0], "submitter") != "1" {
		t.Fatalf("submissions %v", subs)
	}

	// The same email again updates Dana
	f.ok(forms.SubmitID, "", map[string]any{"form": form,
		"answers": map[string]any{ids["email"]: "dana@ledgerly.test", ids["name"]: "Dana Reyes", ids["ask"]: "Again"}})
	contacts = byEmail(f.all("contact"))
	if len(contacts) != 1 || str(contacts["dana@ledgerly.test"], "name") != "Dana Reyes" || str(contacts["dana@ledgerly.test"], "_id") != str(dana, "_id") {
		t.Fatalf("second submission: %v", contacts)
	}
	if n := len(f.all("task")); n != 2 {
		t.Fatalf("tasks after the second: %d", n)
	}

	// A missing required answer is refused, and nothing commits
	res := f.exec(forms.SubmitID, "", map[string]any{"form": form, "answers": map[string]any{ids["email"]: "sam@ledgerly.test"}})
	if res.Common.Code != 422 || !strings.Contains(fmt.Sprint(res.Problems), "answers."+ids["ask"]) {
		t.Fatalf("refusal: %d %+v", res.Common.Code, res.Problems)
	}
	if n := len(f.all("contact")); n != 1 {
		t.Fatalf("a refused submission made a contact: %d", n)
	}
}

// An unpublished form takes no submissions, and publishing refuses a form
// whose check fails.
func TestPublishAndUnpublish(t *testing.T) {
	f := setup(t)
	form, ids := f.contactForm()
	f.ok(forms.UnpublishID, form, map[string]any{})
	f.settle()
	res := f.exec(forms.SubmitID, "", map[string]any{"form": form, "answers": map[string]any{ids["email"]: "a@b.c", ids["ask"]: "x"}})
	if res.Common.Code != 422 || !strings.Contains(fmt.Sprint(res.Problems), "form_unpublished") {
		t.Fatalf("unpublished: %d %+v", res.Common.Code, res.Problems)
	}
	bad := f.ok("record.create", "", map[string]any{"entity": forms.EntityForm, "values": map[string]any{"title": "Bad", "entity": "contact"}}).Target
	f.settle()
	res = f.exec(forms.PublishID, bad, map[string]any{})
	if res.Common.Code != 422 || !strings.Contains(fmt.Sprint(res.Problems), "required_uncovered") {
		t.Fatalf("bad publish: %d %+v", res.Common.Code, res.Problems)
	}
	tok := func() string {
		for _, r := range f.all(forms.EntityForm) {
			if str(r, "_id") == form {
				return str(r, "token")
			}
		}
		return ""
	}
	before := tok()
	f.ok(forms.RotateTokenID, form, map[string]any{})
	if after := tok(); after == before || after == "" {
		t.Fatalf("token %q → %q", before, after)
	}
}

// forms.definition's view: the fields in order with the targets, and the
// problems form.publish would refuse.
func TestView(t *testing.T) {
	f := setup(t)
	form, ids := f.contactForm()
	v, err := forms.View(args(), *f.deps, form)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Fields) != 4 || v.Fields[0].ID != ids["email"] || len(v.Targets) != 1 || len(v.Problems) != 0 {
		t.Fatalf("view %+v", v)
	}
	// A field naming a field its target lacks is a problem
	f.ok("record.create", "", map[string]any{"entity": forms.EntityField, "values": map[string]any{
		"form": form, "kind": "text", "label": "Phone", "target": map[string]any{"record": "primary", "field": "phone"}}})
	f.settle()
	v, _ = forms.View(args(), *f.deps, form)
	if len(v.Problems) != 1 || v.Problems[0].Code != "unknown_field" {
		t.Fatalf("problems %+v", v.Problems)
	}
	if _, err := forms.View(args(), *f.deps, "404"); err == nil {
		t.Fatal("a missing form has a view")
	}
}
