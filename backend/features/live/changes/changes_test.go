package changes_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/changes"
)

func create(id, title string) changes.Command {
	return cmd("record.create", id, map[string]any{"entity": "note", "values": map[string]any{"title": title}})
}

// A preview says what the commands make, change and delete by name, what
// starts by itself, and commits nothing; its apply commits exactly that,
// as one request.
func TestPreviewThenApply(t *testing.T) {
	f := setup(t)
	f.note("old", map[string]any{"title": "Old", "state": "open"})
	f.note("gone", map[string]any{"title": `Gone" for good`})
	before := f.messages()
	p := f.ready(
		cmd("record.create", "", map[string]any{"entity": "note", "values": map[string]any{"title": "New", "about": "old"}}),
		cmd("notes.note.finish", "old", map[string]any{}),
		cmd("record.update", "old", map[string]any{"entity": "note", "set": map[string]any{"title": "Older"}}),
		cmd("record.delete", "gone", map[string]any{"entity": "note"}),
	)
	if after := f.messages(); !maps.Equal(before, after) {
		t.Errorf("the preview committed: %v, then %v", before, after)
	}
	if want := `In Home: makes 1 note in Notes; changes 1 note ("Older") in Notes; deletes 1 note ("Gone' for good") in Notes; may send something out`; p.Summary != want {
		t.Errorf("summary\n%s\nwant\n%s", p.Summary, want)
	}
	if len(p.Changes) != 3 {
		t.Fatalf("changes: %+v", p.Changes)
	}
	made, old := p.Changes[0], p.Changes[1]
	if made.Does != changes.Makes || made.Name != "New" || !slices.Contains(made.Fields, changes.Field{Field: "about", After: "Older (old)"}) || !slices.Contains(made.Fields, changes.Field{Field: "loud", After: "NEW", WorkedOut: true}) {
		t.Errorf("made: %+v", made)
	}
	if !slices.Contains(old.Fields, changes.Field{Field: "State", Before: "Open", After: "Finished"}) || !slices.Contains(old.Fields, changes.Field{Field: "title", Before: "Old", After: "Older"}) {
		t.Errorf("changed: %+v", old)
	}
	if len(p.Follows) != 1 || p.Follows[0].App != "Notes" || p.Follows[0].Title != "Tell the team" || p.Follows[0].Times != 1 || !slices.Equal(p.Follows[0].Outside, []string{"Send mail (mail.outbound@1 send)"}) {
		t.Errorf("follows: %+v", p.Follows)
	}

	a := f.apply(p)
	if a.Already || a.Request == "" || a.Summary != p.Summary {
		t.Errorf("applied: %+v", a)
	}
	if r := f.stored("old"); r["title"] != "Older" || r["state"] != "done" {
		t.Errorf("old is %v", r)
	}
	if r := f.stored("gone"); r != nil {
		t.Errorf("gone is still %v", r)
	}
	if r := f.stored(made.ID); r["title"] != "New" || r["loud"] != "NEW" {
		t.Errorf("made %v", r)
	}
	// One request, sent by claude-code for the account
	s, err := f.p.Stream(context.Background(), features.LocalTenantID, live.AreaRecords)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.GetMsg(context.Background(), a.Seq)
	var e live.Event
	if err != nil || json.Unmarshal(m.Data, &e) != nil || e.RequestID != a.Request || e.Actor != "claude-code" || e.Batch == nil || e.Batch.Index != e.Batch.Count {
		t.Errorf("the last event: %+v %v", e, err)
	}

	// Again: the first commit's answer, and nothing more
	n := f.messages()
	if again := f.apply(p); !again.Already || again.Seq != a.Seq {
		t.Errorf("applied again: %+v", again)
	}
	if !maps.Equal(n, f.messages()) {
		t.Error("applying twice committed twice")
	}
}

// Whatever moved since the preview refuses its apply, and nothing is
// written.
func TestStalePreview(t *testing.T) {
	f := setup(t)
	f.note("a", map[string]any{"title": "A"})
	p := f.ready(create("b", "B"), cmd("record.update", "a", map[string]any{"entity": "note", "set": map[string]any{"title": "Mine"}}))
	f.ok("record.update", "a", map[string]any{"entity": "note", "set": map[string]any{"state": "done"}})
	n := f.messages()
	refuse(t, f, args(), p.ID, p.Summary, changes.CodeStale)
	if !maps.Equal(n, f.messages()) || f.stored("b") != nil || f.stored("a")["title"] != "A" {
		t.Error("a stale preview wrote something")
	}

	// The type changed, so the same command gives another record
	p = f.ready(create("c", "C"))
	f.ok("entity.updateField", "note", map[string]any{"field": "loud", "formula": "title + '!'"})
	res := f.ok("entity.publish", "note", map[string]any{"rev": 4})
	f.wait("records.entityPublished", "entity.note", res.Seq)
	refuse(t, f, args(), p.ID, p.Summary, changes.CodeStale)

	// What is refused now was accepted then
	p = f.ready(cmd("record.delete", "a", map[string]any{"entity": "note"}))
	f.ok("record.delete", "a", map[string]any{"entity": "note"})
	refuse(t, f, args(), p.ID, p.Summary, changes.CodeStale)
}

func refuse(t *testing.T, f *fixture, a features.ServiceArgs, id, summary, code string) {
	t.Helper()
	res, fail := changes.Apply(a, f.deps, changes.ApplyArgs{Preview: id, Summary: summary})
	if fail == nil || fail.ErrorCode != code {
		t.Errorf("apply gave %+v %+v, not %s", res, fail, code)
	}
}

// Only the account that made it, in the tenant it was made in, with the
// summary the person saw, applies a preview.
func TestWhoAppliesAPreview(t *testing.T) {
	f := setup(t)
	p := f.ready(create("a", "A"))
	refuse(t, f, person(77), p.ID, p.Summary, changes.CodeEnded)
	elsewhere := args()
	elsewhere.Principal.TenantID = 42
	refuse(t, f, elsewhere, p.ID, p.Summary, changes.CodeEnded)
	refuse(t, f, args(), p.ID, strings.Replace(p.Summary, "makes 1", "makes 2", 1), changes.CodeSummary)
	refuse(t, f, args(), "nothere", p.Summary, changes.CodeEnded)
	kv, err := f.srv.JS().KeyValue(context.Background(), "change_previews_1")
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := kv.Status(context.Background()); s.TTL() != changes.Keep {
		t.Errorf("previews are kept %s", s.TTL())
	}
	if err := kv.Purge(context.Background(), "1."+p.ID); err != nil { // as its end leaves it
		t.Fatal(err)
	}
	refuse(t, f, args(), p.ID, p.Summary, changes.CodeEnded)
	root := args()
	root.Principal.TenantID = features.RootTenantID
	if _, fail := changes.Show(root, f.deps, changes.PreviewArgs{Commands: []changes.Command{create("a", "A")}}); fail == nil || fail.ErrorCode != changes.CodeRoot {
		t.Errorf("the root tenant: %+v", fail)
	}
}

// Two processes given one preview at once commit it once.
func TestAppliedByTwoProcesses(t *testing.T) {
	f := setup(t)
	other := f.second()
	for range 5 {
		p := f.ready(create("", "Once"), create("", "Twice"))
		n := f.messages()["EVT_1_rec"]
		var wg sync.WaitGroup
		got := make([]changes.Applied, 4)
		for i := range got {
			deps := f.deps
			if i%2 == 1 {
				deps = other
			}
			wg.Go(func() {
				a, fail := changes.Apply(args(), deps, changes.ApplyArgs{Preview: p.ID, Summary: p.Summary})
				if fail != nil {
					t.Errorf("apply %d: %s %s", i, fail.ErrorCode, fail.Message)
				}
				got[i] = a
			})
		}
		wg.Wait()
		if d := f.messages()["EVT_1_rec"] - n; d != 2 {
			t.Fatalf("%d events committed", d)
		}
		for _, a := range got {
			if a.Seq != got[0].Seq || a.Seq == 0 {
				t.Errorf("answers differ: %+v", got)
			}
		}
	}
}

func problem(t *testing.T, p changes.Preview, code, path string) {
	t.Helper()
	if p.Status != "refused" || p.ID != "" || !slices.ContainsFunc(p.Problems, func(x live.Problem) bool { return x.Code == code && x.Path == path }) {
		t.Errorf("not refused with %s at %s: %+v", code, path, p)
	}
}

// What a preview refuses, and why.
func TestRefusedPreviews(t *testing.T) {
	f := setup(t)
	problem(t, f.show(cmd("test.secret", "a", map[string]any{})), changes.CodeSecret, "commands.0")
	problem(t, f.show(create("a", "A"), cmd("test.inner", "a", map[string]any{})), changes.CodeInternal, "commands.1")
	problem(t, f.show(cmd("no.such", "a", map[string]any{})), "unknown_command", "commands.0")
	p := f.show(cmd("entity.create", "", map[string]any{"name": "Book"}), create("a", "A"), create("b", "B"))
	problem(t, p, changes.CodeAreas, "commands")
	if m := p.Problems[0].Message; !strings.Contains(m, "definitions (commands 0) and records (commands 1, 2)") {
		t.Errorf("areas: %s", m)
	}
	p = f.show(create("a", "A"), cmd("record.update", "missing", map[string]any{"entity": "note", "set": map[string]any{"title": "x"}}))
	if p.Status != "refused" || !strings.HasPrefix(p.Problems[0].Path, "commands.1") || p.Problems[0].Fix == "" {
		t.Errorf("a missing record: %+v", p)
	}
	// An app's command naming no target makes something new, or says so
	p = f.show(cmd("notes.note.finish", "", map[string]any{}))
	problem(t, p, "", "commands.0")
	if !strings.Contains(p.Problems[len(p.Problems)-1].Message, "names no target") {
		t.Errorf("no target: %+v", p)
	}
	problem(t, f.show(cmd("test.count", "a", map[string]any{})), changes.CodeRepeatable, "")
	if p := f.show(); p.Status != "refused" {
		t.Errorf("no commands: %+v", p)
	}
	f.note("same", map[string]any{"title": "Same"})
	if p := f.show(cmd("record.update", "same", map[string]any{"entity": "note", "set": map[string]any{"title": "Same"}})); p.Status != "nothing" || p.ID != "" {
		t.Errorf("no change: %+v", p)
	}

	// Publishing an app cannot be taken back: only when asked for
	d := f.ok("app.setInfo", "notes", map[string]any{"description": "Better"})
	var draft struct{ Rev int }
	_ = json.Unmarshal(f.wait("apps.app", "app.notes", d.Seq).Value, &draft)
	publish := cmd("app.publish", "notes", map[string]any{"rev": draft.Rev})
	problem(t, f.show(publish), changes.CodeFinal, "commands.0")
	p, fail := changes.Show(args(), f.deps, changes.PreviewArgs{Commands: []changes.Command{publish}, Irreversible: true})
	if fail != nil || p.Status != "ready" || !strings.HasSuffix(p.Summary, "; cannot be taken back") || len(p.Final) != 1 {
		t.Fatalf("publishing: %+v %+v", p, fail)
	}
	f.apply(p)
}

// Definitions are previewed and applied alike, and what a random token or
// the clock makes differ does not stop an apply.
func TestOtherAreas(t *testing.T) {
	f := setup(t)
	p := f.ready(cmd("entity.create", "book", map[string]any{"name": "Book"}), cmd("entity.addField", "book", map[string]any{"name": "Title", "type": "text"}))
	if p.Summary != "In Home: makes 1 entity type; deletes nothing" || p.Changes[0].Name != "Book" {
		t.Errorf("%+v", p)
	}
	f.apply(p)
	p = f.ready(cmd("test.token", "a", map[string]any{}), cmd("test.stamp", "b", map[string]any{}))
	f.apply(p)
	p = f.ready(cmd("test.stamp", "b", map[string]any{}))
	f.ok("test.set", "b", map[string]any{})
	refuse(t, f, args(), p.ID, p.Summary, changes.CodeStale)
}

// An app's command may change what its sender may not read: the preview
// says so without showing it.
func TestPreviewShowsOnlyWhatOneMayRead(t *testing.T) {
	f := setup(t)
	f.note("s", map[string]any{"title": "Whisper"})
	p := f.ready(cmd("record.update", "s", map[string]any{"entity": "note", "set": map[string]any{"secret": true}}))
	if it := p.Changes[0]; !it.Hidden || it.Name != "" || it.Fields != nil || strings.Contains(p.Summary, "Whisper") {
		t.Errorf("shown: %+v %s", it, p.Summary)
	}
}

// A thousand events commit as one, and more are refused before anything
// is.
func TestLargePreviews(t *testing.T) {
	if testing.Short() {
		t.Skip("large")
	}
	f := setup(t)
	many := func(n int) []changes.Command {
		out := make([]changes.Command, n)
		for i := range out {
			out[i] = create("", "Many")
		}
		return out
	}
	p := f.ready(many(1000)...)
	if len(p.Changes) != 200 || p.More != 800 || !strings.HasPrefix(p.Summary, "In Home: makes 1000 notes in Notes") {
		t.Errorf("%d changes, %d more: %s", len(p.Changes), p.More, p.Summary)
	}
	f.apply(p)
	problem(t, f.show(many(1001)...), changes.CodeTooLarge, "commands")
	noise := make([]byte, 1<<20)
	_, _ = rand.Read(noise)
	problem(t, f.show(create("", hex.EncodeToString(noise))), changes.CodeTooLarge, "")
}

// The commands a preview takes are listed with the apps', and described.
func TestCommands(t *testing.T) {
	f := setup(t)
	all, fail := changes.Commands(args(), f.deps, changes.CommandsArgs{})
	if fail != nil {
		t.Fatal(fail.Message)
	}
	has := func(id string) bool {
		return slices.ContainsFunc(all, func(c changes.CommandInfo) bool { return c.Command == id })
	}
	if !has("record.create") || !has("entity.create") || !has("notes.note.finish") || has("test.secret") || has("test.inner") {
		t.Errorf("listed: %+v", all)
	}
	one, fail := changes.Commands(args(), f.deps, changes.CommandsArgs{Command: "record.create"})
	if fail != nil || len(one) != 1 || len(one[0].Args) == 0 || one[0].Changes != "records" {
		t.Errorf("described: %+v", one)
	}
	if _, fail := changes.Commands(args(), f.deps, changes.CommandsArgs{Command: "test.secret"}); fail == nil {
		t.Error("a secret's command was described")
	}
}

// In the global tenant (forge 77b-3) the summary says who sees it, and the
// preview is applied there and nowhere else.
func TestGlobal(t *testing.T) {
	f := setup(t)
	g := args()
	g.Principal.TenantID = features.GlobalTenantID
	p, fail := changes.Show(g, f.deps, changes.PreviewArgs{Title: "Lessons", Commands: []changes.Command{cmd("entity.create", "", map[string]any{"name": "Lesson plan"})}})
	if fail != nil || p.Status != "ready" {
		t.Fatalf("%+v %+v", p, fail)
	}
	if !strings.HasPrefix(p.Summary, "In Axiom's global space, seen by every tenant: makes 1 ") {
		t.Errorf("summary %q", p.Summary)
	}
	if _, fail := changes.Apply(args(), f.deps, changes.ApplyArgs{Preview: p.ID, Summary: p.Summary}); fail == nil {
		t.Error("applied from another tenant")
	}
	if _, fail := changes.Apply(g, f.deps, changes.ApplyArgs{Preview: p.ID, Summary: p.Summary}); fail != nil {
		t.Errorf("apply: %+v", fail)
	}
}
