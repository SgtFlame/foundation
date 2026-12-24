package changes_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/live/changes"
)

// An applied change is read with its commands, their targets named and
// what each touched, by who applied it alone (forge 77c-1).
func TestReadChange(t *testing.T) {
	f := setup(t)
	f.note("a", map[string]any{"title": "A"})
	done := f.apply(f.ready(
		cmd("record.create", "", map[string]any{"entity": "note", "values": map[string]any{"title": "New"}}),
		cmd("notes.note.finish", "a", map[string]any{}),
		cmd("record.update", "a", map[string]any{"entity": "note", "set": map[string]any{"title": "B"}}),
	))
	d, fail := changes.Read(args(), f.deps, changes.ReadArgs{Request: done.Request})
	if fail != nil {
		t.Fatal(fail.Message)
	}
	if d.Request != done.Request || d.Title != "A change" || d.Tenant != "Home" || d.TenantID != 1 || d.Changes != "records" || len(d.Commands) != 3 {
		t.Fatalf("read %+v", d)
	}
	made := d.Commands[0]
	if made.Target == "" || len(made.Touched) != 1 || made.Touched[0] != (changes.Touched{Type: "note", ID: made.Target, Event: "created"}) {
		t.Errorf("made %+v", made)
	}
	if r := f.stored(made.Target); r["title"] != "New" {
		t.Errorf("%s is %v", made.Target, r)
	}
	for _, c := range d.Commands[1:] {
		if c.Target != "a" || len(c.Touched) != 1 || c.Touched[0].ID != "a" || c.Touched[0].Event != "updated" {
			t.Errorf("changed %+v", c)
		}
	}
	// Another process reads it too, another account does not
	if _, fail := changes.Read(args(), f.second(), changes.ReadArgs{Request: done.Request}); fail != nil {
		t.Error(fail.Message)
	}
	if _, fail := changes.Read(person(77), f.deps, changes.ReadArgs{Request: done.Request}); fail == nil || fail.ErrorCode != changes.CodeUnknown {
		t.Errorf("someone else read it: %+v", fail)
	}
	// Its commands are not listed as a change of their own
	if list, fail := changes.Made(args(), f.deps, changes.MadeArgs{}); fail != nil || len(list) != 1 {
		t.Errorf("listed %+v %+v", list, fail)
	}

	// Taking it back names the change and carries no values
	p, fail := changes.TakeBack(args(), f.deps, changes.TakeBackArgs{Request: done.Request})
	if fail != nil || p.Status != "ready" {
		t.Fatalf("%+v %+v", p, fail)
	}
	back := f.apply(p)
	d, fail = changes.Read(args(), f.deps, changes.ReadArgs{Request: back.Request})
	if fail != nil || d.TakesBack != done.Request || len(d.Commands) != 0 {
		t.Errorf("read %+v %+v", d, fail)
	}

	// Whoever is in the tenant only to help takes nothing out of it
	appDB, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(appDB, authz.Models()...); err != nil {
		t.Fatal(err)
	}
	authz.Contribute(f.reg)
	pol, until := authz.NewPolicy(appDB, f.reg), time.Now().Add(time.Hour)
	if _, err := pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: args().Principal.UserID, RoleID: authz.RoleSupport, Resource: "tenant:1", Helping: true, ExpiresAt: &until}); err != nil {
		t.Fatal(err)
	}
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })
	if _, fail := changes.Read(args(), f.deps, changes.ReadArgs{Request: done.Request}); fail == nil || fail.ErrorCode != changes.CodeHelping {
		t.Errorf("a helper read it: %+v", fail)
	}
}
