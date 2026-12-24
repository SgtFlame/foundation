package changes_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/changes"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

func update(id string, set map[string]any) changes.Command {
	return cmd("record.update", id, map[string]any{"entity": "note", "set": set})
}

func remove(id string) changes.Command {
	return cmd("record.delete", id, map[string]any{"entity": "note"})
}

func (f *fixture) back(request string) changes.Preview {
	f.t.Helper()
	p, fail := changes.TakeBack(args(), f.deps, changes.TakeBackArgs{Request: request, Actor: "claude-code"})
	if fail != nil {
		f.t.Fatalf("take back: %d %s", fail.Code, fail.Message)
	}
	return p
}

// taken takes a change back and gives the change that did.
func (f *fixture) taken(request string) changes.Applied {
	f.t.Helper()
	p := f.back(request)
	if p.Status != "ready" {
		f.t.Fatalf("not taken back: %+v", p.Problems)
	}
	return f.apply(p)
}

func values(r map[string]any) map[string]any {
	r = maps.Clone(r)
	for _, k := range []string{"_seq", "_updatedAt", "_updatedBy"} {
		delete(r, k)
	}
	return r
}

// as sends a command as another person.
func (f *fixture) as(user uint64, typ, target string, a any) {
	f.t.Helper()
	raw, _ := json.Marshal(a)
	res := f.bus.Execute(bus.Request{ServiceArgs: person(user), ID: "as-" + target + typ, Type: typ, Target: target, Args: raw})
	if res.Common.Code >= 300 {
		f.t.Fatalf("%s: %s %+v", typ, res.Common.Message, res.Problems)
	}
}

// A request on records goes back to what was there before it, computed
// values and a deleted record's making included, and forward again.
func TestTakeBackRecords(t *testing.T) {
	f := setup(t)
	f.more()
	f.note("old", map[string]any{"title": "Old", "state": "open", "tags": []string{"a", "b"}})
	f.note("gone", map[string]any{"title": "Gone", "tags": []string{"x"}})
	old, gone := values(f.stored("old")), values(f.stored("gone"))
	if gone["number"] == nil || gone["made"] == nil {
		t.Fatalf("the fixture: %v", gone)
	}
	a := f.apply(f.ready(
		create("new", "New"),
		update("new", map[string]any{"title": "Newer"}),
		cmd("notes.note.finish", "old", map[string]any{}),
		update("old", map[string]any{"title": "Older"}),
		cmd("record.addTo", "old", map[string]any{"entity": "note", "field": "tags", "items": []string{"c"}}),
		cmd("record.removeFrom", "old", map[string]any{"entity": "note", "field": "tags", "items": []string{"b"}}),
		remove("gone"),
	))
	done, doneNew := values(f.stored("old")), values(f.stored("new"))

	p := f.back(a.Request)
	want := `In Home: takes back "A change": brings back 1 note ("Gone") in Notes; changes 1 note ("Old") in Notes; deletes 1 note ("Newer") in Notes; may send something out`
	if p.Status != "ready" || p.Summary != want || p.TakesBack != a.Request {
		t.Errorf("summary\n%s\nwant\n%s\n%+v", p.Summary, want, p.Problems)
	}
	if len(p.Stays) != 1 || !strings.Contains(p.Stays[0], "Send mail") {
		t.Errorf("what stays: %q", p.Stays)
	}
	b := f.apply(p)
	if got := values(f.stored("old")); !sameValues(got, old) {
		t.Errorf("old is\n%v\nnot\n%v", got, old)
	}
	if got := values(f.stored("gone")); !sameValues(got, gone) {
		t.Errorf("gone is\n%v\nnot\n%v", got, gone)
	}
	if f.stored("new") != nil {
		t.Error("what it made is still there")
	}
	found, err := data.Find(args(), f.deps.Records, data.Query{Entity: "note", Where: map[string]json.RawMessage{"title": json.RawMessage(`"Gone"`)}})
	if err != nil || len(found.Records) != 1 || found.Plan.Index == "" {
		t.Errorf("not found by its index: %+v %v", found, err)
	}

	// The list tells of both; the first cannot go back twice
	list, fail := changes.Made(args(), f.deps, changes.MadeArgs{})
	if fail != nil || len(list) != 2 || list[0].TakesBack != a.Request || list[1].TakenBackBy != b.Request || list[1].Summary != a.Summary {
		t.Errorf("the list: %+v %+v", list, fail)
	}
	problem(t, f.back(a.Request), changes.CodeTaken, "")

	// Taking back the taking back
	f.taken(b.Request)
	if got := values(f.stored("old")); !sameValues(got, done) {
		t.Errorf("again old is\n%v\nnot\n%v", got, done)
	}
	if got := values(f.stored("new")); !sameValues(got, doneNew) || f.stored("gone") != nil {
		t.Errorf("again new is\n%v\nnot\n%v", got, doneNew)
	}
}

// sameValues compares lists as sets: an item put back goes to the end.
func sameValues(a, b map[string]any) bool {
	sorted := func(r map[string]any) map[string]any {
		r = maps.Clone(r)
		if l, ok := r["tags"].([]any); ok {
			set := map[any]bool{}
			for _, x := range l {
				set[x] = true
			}
			r["tags"] = set
		}
		return r
	}
	return reflect.DeepEqual(sorted(a), sorted(b))
}

// more gives notes a number, a time of making, tags and an index.
func (f *fixture) more() {
	f.t.Helper()
	for _, x := range []map[string]any{{"name": "number", "type": "autoNumber"}, {"name": "made", "type": "createdAt"}, {"name": "tags", "type": "tags"}} {
		f.ok("entity.addField", "note", x)
	}
	seq := f.ok("entity.addIndex", "note", map[string]any{"fields": []string{"title"}}).Seq
	var e struct{ Rev int }
	_ = json.Unmarshal(f.wait(entities.DraftProjector, "entity.note", seq).Value, &e)
	res := f.ok("entity.publish", "note", map[string]any{"rev": e.Rev})
	f.wait(entities.PublishedProjector, "entity.note", res.Seq)
	if err := data.Follow(args(), f.deps.Records); err != nil {
		f.t.Fatal(err)
	}
}

// What someone changed since refuses, by name; what they changed beside it
// stays as they left it.
func TestTakeBackWhatOthersChanged(t *testing.T) {
	f := setup(t)
	f.deps.Records.Users = func(uint64, []uint64) map[uint64]data.User { return map[uint64]data.User{77: {DisplayName: "Ada"}} }
	f.note("a", map[string]any{"title": "A"})
	a := f.apply(f.ready(update("a", map[string]any{"title": "Mine"}), create("b", "B")))

	f.as(77, "record.update", "a", map[string]any{"entity": "note", "set": map[string]any{"state": "done"}})
	if p := f.back(a.Request); p.Status != "ready" {
		t.Errorf("another field refused it: %+v", p.Problems)
	}
	f.as(77, "record.update", "b", map[string]any{"entity": "note", "set": map[string]any{"title": "Hers"}})
	p := f.back(a.Request)
	problem(t, p, changes.CodeSince, "note.b")
	if m := p.Problems[0].Message; !strings.HasPrefix(m, `Note "Hers" (b) was changed since by Ada at `) {
		t.Error(m)
	}
	f.as(77, "record.delete", "b", map[string]any{"entity": "note"})
	p = f.back(a.Request)
	if p.Status != "ready" || len(p.Changes) != 1 || !strings.Contains(strings.Join(p.Stays, "|"), "Note b is gone already") {
		t.Errorf("what is gone already: %+v", p)
	}
	f.apply(p)
	if r := f.stored("a"); r["title"] != "A" || r["state"] != "done" {
		t.Errorf("a is %v", r)
	}

	// A field of it, changed in a later change of the same account
	first := f.apply(f.ready(update("a", map[string]any{"title": "One"})))
	second := f.apply(f.ready(update("a", map[string]any{"title": "Two"})))
	p = f.back(first.Request)
	problem(t, p, changes.CodeSince, "note.a")
	if x := p.Problems[0]; !strings.HasPrefix(x.Message, `title of Note "Two" (a) was changed since by this account`) || x.Fix != "take back "+second.Request+" first" {
		t.Errorf("%+v", x)
	}
	f.taken(second.Request)
	f.taken(first.Request)
	if f.stored("a")["title"] != "A" {
		t.Errorf("a is %v", f.stored("a"))
	}

	// Deleted by someone, or made again since
	upd := f.apply(f.ready(update("a", map[string]any{"title": "Mine"})))
	del := f.apply(f.ready(remove("a")))
	p = f.back(upd.Request)
	problem(t, p, changes.CodeSince, "note.a")
	if !strings.Contains(p.Problems[0].Message, "was deleted since by this account") {
		t.Error(p.Problems[0].Message)
	}
	f.as(77, "record.create", "a", map[string]any{"entity": "note", "values": map[string]any{"title": "Another"}})
	problem(t, f.back(del.Request), changes.CodeSince, "note.a")
}

// A record made is not taken away under the ones made since that point to
// it without saying so.
func TestTakeBackSaysWhatPointsToIt(t *testing.T) {
	f := setup(t)
	a := f.apply(f.ready(create("a", "A"), create("b", "B")))
	f.note("c", map[string]any{"title": "C", "about": "a"})
	p := f.back(a.Request)
	if !strings.HasSuffix(p.Summary, "; leaves 1 note that pointed to what it deletes") {
		t.Error(p.Summary)
	}
}

// Only one's own changes, in the tenant they were made in, and only as far
// as the account's permissions and the type's rules reach.
func TestWhoTakesBack(t *testing.T) {
	f := setup(t)
	a := f.apply(f.ready(create("a", "A")))
	other := person(77)
	elsewhere := args()
	elsewhere.Principal.TenantID = 99
	for _, who := range []features.ServiceArgs{other, elsewhere} {
		if _, fail := changes.TakeBack(who, f.deps, changes.TakeBackArgs{Request: a.Request}); fail == nil || fail.ErrorCode != changes.CodeUnknown {
			t.Errorf("another's: %+v", fail)
		}
		if list, fail := changes.Made(who, f.deps, changes.MadeArgs{}); fail != nil || len(list) != 0 {
			t.Errorf("another's list: %v %+v", list, fail)
		}
	}
	// Records only certain commands may write
	f.ok("entity.setAccess", "note", map[string]any{"access": map[string]any{"commands": []string{"notes.note.finish"}}})
	res := f.ok("entity.publish", "note", map[string]any{"rev": 4})
	f.wait(entities.PublishedProjector, "entity.note", res.Seq)
	p := f.back(a.Request)
	problem(t, p, "written_by", "note.a")
	if !strings.Contains(p.Problems[0].Message, "notes.note.finish") {
		t.Errorf("%+v", p.Problems)
	}
	// A client cannot send the command itself
	problem(t, f.show(cmd(data.PutBackCommand, "a", map[string]any{"entity": "note"})), changes.CodeInternal, "commands.0")
}

// Definitions go back by their own undo, and what cannot is said.
func TestTakeBackDefinitions(t *testing.T) {
	f := setup(t)
	a := f.apply(f.ready(cmd("entity.create", "book", map[string]any{"name": "Book"}), cmd("entity.addField", "book", map[string]any{"name": "Title", "type": "text"})))
	b := f.apply(f.ready(cmd("entity.setInfo", "book", map[string]any{"name": "Tome"})))
	p := f.back(a.Request)
	problem(t, p, changes.CodeSince, "entity:book")
	if p.Problems[0].Fix != "take back "+b.Request+" first" {
		t.Errorf("%+v", p.Problems[0])
	}
	f.taken(b.Request)
	p = f.back(a.Request)
	if p.Status != "ready" || !strings.Contains(p.Summary, "deletes 1 entity type") {
		t.Fatalf("%s %+v", p.Summary, p.Problems)
	}
	c := f.apply(p)
	problem(t, f.back(a.Request), changes.CodeTaken, "")
	f.taken(c.Request)

	// Publishing stays
	pub, fail := changes.Show(args(), f.deps, changes.PreviewArgs{Title: "Out", Irreversible: true, Commands: []changes.Command{cmd("app.publish", "notes", map[string]any{"rev": 5})}})
	if fail != nil || pub.Status != "ready" {
		t.Fatalf("%+v %+v", pub, fail)
	}
	p = f.back(f.apply(pub).Request)
	problem(t, p, changes.CodeNoBack, "")
}

// A process that stopped between committing and noting it leaves a change
// that is listed and taken back all the same.
func TestTakeBackUnnoted(t *testing.T) {
	f := setup(t)
	p := f.ready(create("a", "A"), create("b", "B"))
	a := f.apply(p)
	kv, err := f.srv.JS().KeyValue(t.Context(), "changes_made_1")
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := kv.Keys(t.Context())
	e, _ := kv.Get(t.Context(), keys[0])
	var r map[string]any
	_ = json.Unmarshal(e.Value(), &r)
	delete(r, "seq")
	raw, _ := json.Marshal(r)
	if _, err := kv.Put(t.Context(), keys[0], raw); err != nil {
		t.Fatal(err)
	}
	f.taken(a.Request)
	if f.stored("a") != nil || f.stored("b") != nil {
		t.Error("still there")
	}
	// One that was refused is not listed
	p = f.ready(create("a", "A"))
	f.ok("record.create", "a", map[string]any{"entity": "note"})
	refuse(t, f, args(), p.ID, p.Summary, changes.CodeStale)
	if list, _ := changes.Made(args(), f.deps, changes.MadeArgs{}); len(list) != 2 {
		t.Errorf("the list: %+v", list)
	}
}
