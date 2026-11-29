package asana_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/infra/providers/cassette"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/asana"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/asana/asanasim"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/trackertest"
)

// base is the cassettes' API root.
const base = "https://app.asana.test"

func seeded() (*asanasim.Server, string) {
	sim := asanasim.New()
	project, _ := sim.Seed(asanasim.Project{Name: "Website relaunch", Sections: []string{"To do", "Doing", "Done"}, Members: []string{"Grace Hopper"}, Tags: []string{"Launch"}, Tasks: 5})
	return sim, project
}

// session replays file. ASANA_CASSETTE=write writes it again from the
// simulator (asanasim, written from Asana's API reference);
// TRACKER_RECORD=1 records it from a real project (ASANA_TOKEN and
// ASANA_PROJECT, deferred until Dec 15), rebased onto base.
func session(t *testing.T, file string) (*asana.Session, string) {
	t.Helper()
	_, project := seeded()
	switch {
	case os.Getenv("TRACKER_RECORD") == "1":
		token, p := os.Getenv("ASANA_TOKEN"), os.Getenv("ASANA_PROJECT")
		if token == "" || p == "" {
			t.Skip("recording needs ASANA_TOKEN and ASANA_PROJECT")
		}
		r := cassette.Record(t, file, "asana", "recorded "+time.Now().UTC().Format("2006-01-02"), nil)
		r.From, r.To = asana.API, base
		s, err := asana.New(asana.Settings{Token: token}, asana.Options{HTTP: r.Client()})
		if err != nil {
			t.Fatal(err)
		}
		return s, p
	case os.Getenv("ASANA_CASSETTE") == "write":
		sim, _ := seeded()
		srv := httptest.NewServer(sim)
		t.Cleanup(srv.Close)
		r := cassette.Record(t, file, "asana", "written from Asana's REST API reference (developers.asana.com/reference) through asanasim", nil)
		r.From, r.To = srv.URL, base
		s, err := asana.New(asana.Settings{Token: "good-token"}, asana.Options{Base: srv.URL, HTTP: r.Client()})
		if err != nil {
			t.Fatal(err)
		}
		return s, project
	}
	s, err := asana.New(asana.Settings{Token: "good-token"}, asana.Options{Base: base, HTTP: cassette.Replay(t, file).Client()})
	if err != nil {
		t.Fatal(err)
	}
	return s, project
}

func ctxFor(op string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: tracker.Ref, Operation: op}
}

func caller(s adapter.Session) trackertest.Caller {
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		return s.Call(ctxFor(op), op, raw)
	}
}

// The contract suite against the cassette.
func TestContract(t *testing.T) {
	s, p := session(t, "testdata/contract.json")
	trackertest.Run(t, caller(s), trackertest.Options{Board: p, KeyPrefix: "suite"})
}

func live(t *testing.T, sim *asanasim.Server, token string) *asana.Session {
	t.Helper()
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	s, err := asana.New(asana.Settings{Token: token}, asana.Options{Base: srv.URL, Poll: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type watcher struct {
	mu     sync.Mutex
	events []adapter.Event
}

func (w *watcher) got() []adapter.Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]adapter.Event(nil), w.events...)
}

func watch(t *testing.T, s *asana.Session, cursor string) *watcher {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	w := &watcher{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c := ctxFor("")
		c.Context = ctx
		var cur json.RawMessage
		if cursor != "" {
			cur = json.RawMessage(cursor)
		}
		_ = s.Watch(c, cur, func(e adapter.Event) error {
			w.mu.Lock()
			w.events = append(w.events, e)
			w.mu.Unlock()
			return nil
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
	return w
}

func (w *watcher) wait(t *testing.T, what string, ok func(adapter.Event) bool) adapter.Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, e := range w.got() {
			if ok(e) {
				return e
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no event for %s; have %d", what, len(w.got()))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func payload(e adapter.Event) (p struct {
	ID, Card, Version, Change string
	Fields                    []string
}) {
	_ = json.Unmarshal(e.Payload, &p)
	return
}

// The suite again on the simulator with Watch running, so the events
// carry the tasks' versions; a change made in Asana is reported, and so is
// everything after the sync token expires.
func TestWatch(t *testing.T) {
	sim, project := seeded()
	s := live(t, sim, "good-token")
	w := watch(t, s, "")
	// the first read gives the project its token; the suite starts after
	time.Sleep(200 * time.Millisecond)
	trackertest.Run(t, caller(s), trackertest.Options{Board: project, KeyPrefix: "watch", Events: w.got})

	task := sim.Tasks(project)[0]
	v := sim.Change(task.GID, map[string]any{"name": "Renamed in Asana"})
	e := w.wait(t, "a change in Asana", func(e adapter.Event) bool { p := payload(e); return p.Card == task.GID && p.Version == v })
	if e.Name != "card.changed" || e.Cursor == nil {
		t.Fatalf("the change's event: %s %s", e.Payload, e.Cursor)
	}

	// an expired token: every task is reported again, by version
	sim.Expire()
	other := sim.Tasks(project)[1]
	v2 := sim.Change(other.GID, map[string]any{"notes": "Changed while the token expired"})
	w.wait(t, "the resync", func(e adapter.Event) bool {
		p := payload(e)
		return strings.HasPrefix(p.ID, "rs-") && p.Card == other.GID && p.Version == v2
	})
}

// Asana's errors as connector errors; subtasks as the checklist, tags as
// labels and the first assignee.
func TestErrorsAndFields(t *testing.T) {
	sim, project := seeded()
	call := caller(live(t, sim, "good-token"))
	code := func(err error) string {
		if ce := connectors.AsError(err); ce != nil {
			return ce.Code
		}
		return ""
	}
	if _, err := caller(live(t, sim, "bad"))("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Errorf("a bad token = %v, want auth", err)
	}
	if _, err := call("card.get", map[string]any{"id": "no-such-task"}); code(err) != connectors.CodeNotFound {
		t.Errorf("an invalid id = %v, want notFound", err)
	}
	if _, err := call("card.get", map[string]any{"id": "42"}); code(err) != connectors.CodeNotFound {
		t.Errorf("an unknown task = %v, want notFound", err)
	}
	sim.Throttle(1)
	_, err := call("check", map[string]any{})
	if ce := connectors.AsError(err); ce == nil || ce.Code != connectors.CodeRateLimited || ce.RetryAfterMs != 30_000 || !ce.Retry {
		t.Errorf("a 429 = %#v, want rateLimited after 30 s", ce)
	}

	var b struct {
		Lists   []tracker.List
		Labels  []tracker.Label
		Members []tracker.Member
	}
	raw, err := call("board.get", map[string]any{"id": project})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &b)
	if len(b.Lists) != 3 || len(b.Labels) != 1 || len(b.Members) != 2 || b.Lists[1].Name != "Doing" {
		t.Fatalf("board.get: %+v", b)
	}
	raw, err = call("card.create", map[string]any{"key": "k1", "board": project, "list": b.Lists[1].ID, "title": "Fields", "description": "Steps",
		"assignees": []string{b.Members[1].ID, b.Members[0].ID}, "due": "2026-12-01T09:30:00Z", "labels": []string{b.Labels[0].ID},
		"checklist": []map[string]any{{"text": "One", "done": true}, {"text": "Two", "done": false}}})
	if err != nil {
		t.Fatal(err)
	}
	var c tracker.Card
	_ = json.Unmarshal(raw, &c)
	if c.Key != "k1" || c.List != b.Lists[1].ID || c.Description != "Steps" || len(c.Assignees) != 1 || c.Assignees[0] != b.Members[1].ID || c.Due != "2026-12-01" ||
		len(c.Labels) != 1 || len(c.Checklist) != 2 || !c.Checklist[0].Done || c.Checklist[1].Text != "Two" || c.Position <= 0 {
		t.Fatalf("the created card: %+v", c)
	}
	items := []map[string]any{{"id": c.Checklist[1].ID, "text": "Two", "done": true}, {"text": "Three", "done": false}}
	raw, err = call("card.update", map[string]any{"id": c.ID, "version": c.Version, "set": map[string]any{"checklist": items, "labels": []string{}, "assignees": []string{}, "due": ""}})
	if err != nil {
		t.Fatal(err)
	}
	var u tracker.Card
	_ = json.Unmarshal(raw, &u)
	if len(u.Checklist) != 2 || u.Checklist[0].Text != "Two" || !u.Checklist[0].Done || u.Checklist[1].Text != "Three" || len(u.Labels) != 0 || len(u.Assignees) != 0 || u.Due != "" || u.Key != "k1" {
		t.Fatalf("the updated card: %+v", u)
	}
	// a move to a position puts the card before the first past it
	raw, err = call("card.move", map[string]any{"id": c.ID, "list": b.Lists[0].ID, "position": 1500.0, "version": u.Version})
	if err != nil {
		t.Fatal(err)
	}
	var m tracker.Card
	_ = json.Unmarshal(raw, &m)
	if m.List != b.Lists[0].ID || m.Position != 2048 {
		t.Fatalf("the moved card: list %s position %v (want %s, 2048)", m.List, m.Position, b.Lists[0].ID)
	}
	// another session (another process) finds the task by its key
	raw, err = caller(live(t, sim, "good-token"))("card.create", map[string]any{"key": "k1", "board": project, "list": b.Lists[0].ID, "title": "Again"})
	var again tracker.Card
	_ = json.Unmarshal(raw, &again)
	if err != nil || again.ID != c.ID {
		t.Fatalf("a create with the same key from another session: %+v, %v", again, err)
	}
}

func TestType(t *testing.T) {
	if ps := connectors.CheckType(asana.Type(), func(ref string) (connectors.Contract, bool) {
		return tracker.Contract(), ref == tracker.Ref
	}); len(ps) > 0 {
		t.Fatal(ps)
	}
}
