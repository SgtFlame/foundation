package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/services/appservice"
	appimpl "github.com/SgtFlame/foundation/backend/features/apps/services/appservice/impl"
	"github.com/SgtFlame/foundation/backend/features/authz"
	crmapp "github.com/SgtFlame/foundation/backend/features/crm/app"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/nexus/feedback"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// crmStack is the feedback stack with the CRM's records and roles in tenant
// 1 (its commands, tools and triggers need features this stack has not):
// Ana is a sales manager and Bo and Cy are reps. asked counts the times
// someone's email was read.
type crmStack struct {
	*feedbackStack
	mu    sync.Mutex
	asked int
}

func newCRMStack(t *testing.T) *crmStack {
	f := &crmStack{feedbackStack: newFeedbackStack(t)}
	d, err := crmapp.Document()
	if err != nil {
		t.Fatal(err)
	}
	m := d.Manifest
	d.Manifest = apps.Manifest{ID: m.ID, Name: m.Name, Description: m.Description, Entities: m.Entities, Roles: m.Roles}
	d.Parts.Graphs = nil
	svc := appimpl.New(appimpl.WithDeps(func() appimpl.Deps {
		return appimpl.Deps{Projections: f.p, DB: f.install.DB, Bus: f.bus, Subscriptions: f.subs, Registry: f.reg}
	}))
	as := features.ServiceArgs{Ctx: t.Context(), Principal: features.ServicePrincipal(1)}
	if resp := svc.Import(appservice.ImportArgs{ServiceArgs: as, Document: d}); resp.Common.Code >= 300 {
		t.Fatalf("importing the CRM: %+v", resp)
	}
	if res := f.bus.Execute(bus.Request{ServiceArgs: as, ID: "crm-install", Type: "app.install", Target: crmapp.AppID, Args: json.RawMessage(`{"version":1}`)}); res.Common.Code >= 300 {
		t.Fatalf("installing the CRM: %+v", res)
	}
	until(t, "the CRM running", func() bool {
		_, ok := installs.Running(t.Context(), f.p, 1, crmapp.AppID)
		return ok
	})
	for u, role := range map[uint64]string{ana: "manager", bo: "rep", cy: "rep"} {
		until(t, "the CRM's roles", func() bool {
			roles, _ := f.pol.Roles()
			for id, r := range roles {
				if r.App == crmapp.AppID && r.AppRole == role && r.TenantID == 1 {
					_, err := f.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: u, RoleID: id, Resource: "tenant:1"})
					return err == nil
				}
			}
			return false
		})
	}
	f.fb.Person = func(_ context.Context, user uint64) (string, string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.asked++
		switch user {
		case bo:
			return "Bo@Outside.Example", "Bo Berg"
		case gina:
			return "", "Gina"
		}
		return fmt.Sprintf("u%d@example.com", user), fmt.Sprint("User ", user)
	}
	return f
}

func (f *crmStack) reads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked
}

func (f *crmStack) contact(as uint64, id string, values map[string]any) {
	f.t.Helper()
	f.tasks(as, "record.create", id, map[string]any{"entity": crmapp.EntityContact, "values": values})
}

// Forge 68n-2: a post becomes a note on its author's contact, found by
// their account's email; someone the CRM does not know is added with the
// first note, and only then.
func TestFeedbackCRM(t *testing.T) {
	f := newCRMStack(t)
	f.post("p1", "Export **crashes** on `![x](http://evil.example/a.png)`\n\nEvery time.")
	v, fail := f.fb.CRMLook(user(ana), "2", "p1")
	if fail != nil || !v.CRM || v.Poster.Name != "Bo Berg" || v.Poster.Email != "bo@outside.example" || len(v.Contacts) != 0 || v.Note != nil || v.SpaceName != "Town square" {
		t.Fatalf("an unknown author: %+v %+v", v, fail)
	}
	if n := len(f.find(ana, crmapp.EntityContact, map[string]any{})); n != 0 {
		t.Fatalf("looking added %d contacts", n)
	}

	// Pressed by several at once: one contact, one note
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if n, fail := f.fb.AddToCRM(user(ana), "2", "p1", feedback.AddCRM{Note: "Call **them**"}); fail != nil || n.ID != "fb2-p1" || n.Contact == nil || n.Contact.Name != "Bo Berg" {
				t.Errorf("at once: %+v %+v", n, fail)
			}
		})
	}
	wg.Wait()
	people := f.find(ana, crmapp.EntityContact, map[string]any{})
	if len(people) != 1 || len(f.find(ana, crmapp.EntityActivity, map[string]any{})) != 1 {
		t.Fatalf("%d contacts, not one with one note", len(people))
	}
	c := people[0]
	if str(c, "email") != "bo@outside.example" || str(c, "source") != "Feedback in Town square" || str(c, "owner") != fmt.Sprint(ana) || len(c["tags"]) > 4 {
		t.Fatalf("the contact: %s", c)
	}
	a := f.get(ana, crmapp.EntityActivity, "fb2-p1")
	body := str(a, "body")
	if str(a, "type") != "note" || str(a, "contact") != str(c, "_id") || str(a, "owner") != fmt.Sprint(ana) || str(a, "done") != "true" ||
		!strings.Contains(string(a["source"]), "workbench:nexusChannel/town-general?message=p1\\u0026tenant=2") && !strings.Contains(string(a["source"]), "workbench:nexusChannel/town-general?message=p1&tenant=2") {
		t.Fatalf("the note: %s", a)
	}
	if !strings.HasPrefix(body, "> Export crashes on ") || !strings.HasSuffix(body, "\n\nCall **them**") || strings.Contains(body, "![x](") {
		t.Fatalf("its body: %q", body)
	}
	if v, _ = f.fb.CRMLook(user(ana), "2", "p1"); v.Note == nil || v.Note.Contact == nil || v.Note.Contact.ID != str(c, "_id") {
		t.Fatalf("looked at again: %+v", v)
	}
	// Nothing of it is in the space's tenant
	if m := f.in2(nexus.EntityMessage, "p1"); m["feedback"] != nil || len(f.linksOf("p1")) != 0 {
		t.Fatalf("the space knows: %s", m)
	}

	// The next post finds the contact, with its company and open deals
	f.tasks(ana, "record.create", "acme", map[string]any{"entity": crmapp.EntityCompany, "values": map[string]any{"name": "Acme"}})
	f.tasks(ana, "record.update", str(c, "_id"), map[string]any{"entity": crmapp.EntityContact, "set": map[string]any{"company": "acme"}})
	f.tasks(ana, "record.create", "pipe", map[string]any{"entity": crmapp.EntityPipeline, "values": map[string]any{"name": "Sales"}})
	for id, category := range map[string]string{"new": "open", "won": "won"} {
		f.tasks(ana, "record.create", id, map[string]any{"entity": crmapp.EntityStage, "values": map[string]any{"pipeline": "pipe", "name": id, "category": category}})
		f.tasks(ana, "record.create", "deal-"+id, map[string]any{"entity": crmapp.EntityDeal, "values": map[string]any{"name": "Deal " + id, "pipeline": "pipe", "stage": id, "company": "acme"}})
	}
	f.post("p2", "Another thing")
	v, fail = f.fb.CRMLook(user(ana), "2", "p2")
	if fail != nil || len(v.Contacts) != 1 || v.Contacts[0].Company == nil || v.Contacts[0].Company.Name != "Acme" || len(v.Contacts[0].Deals) != 1 || v.Contacts[0].Deals[0].ID != "deal-new" || !v.Contacts[0].MayChange {
		t.Fatalf("a known author: %+v %+v", v, fail)
	}
	if _, fail = f.fb.AddToCRM(user(ana), "2", "p2", feedback.AddCRM{Deal: "deal-new"}); fail != nil {
		t.Fatal(fail.Message)
	}
	if a = f.get(ana, crmapp.EntityActivity, "fb2-p2"); str(a, "deal") != "deal-new" || str(a, "company") != "acme" || str(a, "body") != "> Another thing" {
		t.Fatalf("the second note: %s", a)
	}

	// A deleted note may be made again
	f.tasks(ana, "record.delete", "fb2-p2", map[string]any{"entity": crmapp.EntityActivity})
	if n, fail := f.fb.AddToCRM(user(ana), "2", "p2", feedback.AddCRM{}); fail != nil || n.ID != "fb2-p2" {
		t.Fatalf("made again: %+v %+v", n, fail)
	}
}

func (f *crmStack) linksOf(message string) []data.Record {
	d := f.data
	res, _ := data.Find(features.ServiceArgs{Ctx: context.Background(), Principal: features.ServicePrincipal(features.GlobalTenantID)}, d,
		data.Query{Entity: nexus.EntityFeedback, Where: map[string]json.RawMessage{"message": json.RawMessage(`"` + message + `"`)}})
	return res.Records
}

// Who may: both checks before anyone's email is read, and the CRM's own
// rules for whose contact it is.
func TestFeedbackCRMAccess(t *testing.T) {
	f := newCRMStack(t)
	f.post("p1", "It broke")
	look := func(as features.ServiceArgs) *features.ServiceResponse {
		_, fail := f.fb.CRMLook(as, "2", "p1")
		return fail
	}
	refusedWith(t, "a writer of the space", look(user(bo)), "access_denied")
	refusedWith(t, "a guest moderator", look(inGlobal(gina, true)), "members_only")
	refusedWith(t, "a member not in the space", look(user(dan)), "not_a_guest")
	_, fail := f.fb.AddToCRM(inGlobal(gina, true), "2", "p1", feedback.AddCRM{})
	refusedWith(t, "a guest moderator adding", fail, "members_only")
	// A moderator with no role in the CRM
	if _, err := f.pol.Grant(t.Context(), nil, authz.GrantArgs{UserID: dee, RoleID: authz.RoleGlobalSpacesAdmin, Resource: "tenant:2"}); err != nil {
		t.Fatal(err)
	}
	refusedWith(t, "no role in the CRM", look(user(dee)), "access_denied")
	_, fail = f.fb.AddToCRM(user(dee), "2", "p1", feedback.AddCRM{})
	refusedWith(t, "adding with no role in the CRM", fail, "access_denied")
	if n := f.reads(); n != 0 {
		t.Fatalf("an email was read %d times for people who may not", n)
	}

	// A rep may not log on a colleague's contact, nor add a second one
	f.there(inGlobal(ana, false), "space.setRole", "town", map[string]any{"user": fmt.Sprint(bo), "role": "moderator"})
	f.contact(ana, "hers", map[string]any{"name": "Bo B.", "email": "bo@outside.example", "owner": fmt.Sprint(ana)})
	v, fail := f.fb.CRMLook(user(bo), "2", "p1")
	if fail != nil || len(v.Contacts) != 1 || v.Contacts[0].MayChange {
		t.Fatalf("a colleague's contact: %+v %+v", v, fail)
	}
	for _, a := range []feedback.AddCRM{{}, {Contact: "hers"}} {
		_, fail = f.fb.AddToCRM(user(bo), "2", "p1", a)
		refusedWith(t, "a colleague's contact", fail, "access_denied")
	}
	// Several with the address: one is chosen
	f.contact(ana, "shared1", map[string]any{"name": "Bo", "email": "bo@outside.example"})
	f.contact(ana, "shared2", map[string]any{"name": "Bo", "email": "bo@outside.example"})
	_, fail = f.fb.AddToCRM(user(bo), "2", "p1", feedback.AddCRM{})
	refusedWith(t, "several contacts", fail, "several_contacts")
	_, fail = f.fb.AddToCRM(user(bo), "2", "p1", feedback.AddCRM{Contact: "shared2", Deal: "nope"})
	refusedWith(t, "no such deal", fail, "no_deal")
	if n, fail := f.fb.AddToCRM(user(bo), "2", "p1", feedback.AddCRM{Contact: "shared2"}); fail != nil || n.Contact == nil || n.Contact.ID != "shared2" {
		t.Fatalf("the chosen one: %+v %+v", n, fail)
	}

	// Someone with no address is not added
	f.there(inGlobal(gina, true), "message.post", "g1", map[string]any{"channel": "town-general", "text": "Hello"})
	_, fail = f.fb.AddToCRM(user(ana), "2", "g1", feedback.AddCRM{})
	refusedWith(t, "an author with no address", fail, "no_email")
}
