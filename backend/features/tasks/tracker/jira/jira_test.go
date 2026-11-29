package jira_test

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
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/jira"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/jira/jirasim"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/trackertest"
)

// base is the cassettes' API root.
const base = "https://acme.jira.test"

func seeded() (*jirasim.Server, string) {
	sim := jirasim.New()
	team, _ := sim.Seed(jirasim.Project{Key: "WEB", Name: "Website", Statuses: []string{"To Do", "In Progress", "Done"}, Members: []string{"Grace Hopper"}, Issues: 5})
	return sim, team
}

// session replays file. JIRA_CASSETTE=write writes it again from the
// simulator (jirasim, written from Jira's GraphQL reference);
// TRACKER_RECORD=1 records it from a real team (JIRA_API_KEY and
// JIRA_TEAM, deferred until Dec 15), rebased onto base.
func session(t *testing.T, file string) (*jira.Session, string) {
	t.Helper()
	_, team := seeded()
	switch {
	case os.Getenv("TRACKER_RECORD") == "1":
		key, tm := os.Getenv("JIRA_API_TOKEN"), os.Getenv("JIRA_PROJECT")
		if key == "" || tm == "" || os.Getenv("JIRA_SITE") == "" {
			t.Skip("recording needs JIRA_SITE, JIRA_EMAIL, JIRA_API_TOKEN and JIRA_PROJECT")
		}
		r := cassette.Record(t, file, "jira", "recorded "+time.Now().UTC().Format("2006-01-02"), nil)
		r.From, r.To = os.Getenv("JIRA_SITE"), base
		s, err := jira.New(jira.Settings{Site: base, Email: os.Getenv("JIRA_EMAIL"), APIToken: key}, jira.Options{Base: os.Getenv("JIRA_SITE"), HTTP: r.Client()})
		if err != nil {
			t.Fatal(err)
		}
		return s, tm
	case os.Getenv("JIRA_CASSETTE") == "write":
		sim, _ := seeded()
		srv := httptest.NewServer(sim)
		t.Cleanup(srv.Close)
		r := cassette.Record(t, file, "jira", "written from Jira's REST reference (developer.atlassian.com) through jirasim", nil)
		r.From, r.To = srv.URL, base
		s, err := jira.New(jira.Settings{Site: base, Email: jirasim.Email, APIToken: jirasim.Token}, jira.Options{Base: srv.URL, HTTP: r.Client()})
		if err != nil {
			t.Fatal(err)
		}
		return s, team
	}
	s, err := jira.New(jira.Settings{Site: base, Email: jirasim.Email, APIToken: jirasim.Token}, jira.Options{Base: base, HTTP: cassette.Replay(t, file).Client()})
	if err != nil {
		t.Fatal(err)
	}
	return s, team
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
	s, team := session(t, "testdata/contract.json")
	trackertest.Run(t, caller(s), trackertest.Options{Board: team, KeyPrefix: "suite"})
}

func live(t *testing.T, sim *jirasim.Server, key string) *jira.Session {
	t.Helper()
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	s, err := jira.New(jira.Settings{Site: base, Email: jirasim.Email, APIToken: key}, jira.Options{Base: srv.URL, Poll: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The suite again on the simulator with Watch running, so the events carry
// the issues' versions; and a change made in Jira is reported.
func TestWatch(t *testing.T) {
	sim, team := seeded()
	s := live(t, sim, jirasim.Token)
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var events []adapter.Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		c := ctxFor("")
		c.Context = ctx
		_ = s.Watch(c, nil, func(e adapter.Event) error {
			mu.Lock()
			events = append(events, e)
			mu.Unlock()
			return nil
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
	got := func() []adapter.Event {
		mu.Lock()
		defer mu.Unlock()
		return append([]adapter.Event(nil), events...)
	}
	time.Sleep(200 * time.Millisecond) // the first read gives the team its cursor
	trackertest.Run(t, caller(s), trackertest.Options{Board: team, KeyPrefix: "watch", Events: got})

	is := sim.Issues(team)[0]
	v := strings.Replace(sim.Change(is.ID, map[string]any{"summary": "Renamed in Jira"}), "+0000", "Z", 1)
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, e := range got() {
			var p struct{ Card, Version string }
			_ = json.Unmarshal(e.Payload, &p)
			if p.Card == is.ID && p.Version == v {
				if e.Cursor == nil || strings.Contains(e.ID, ":") {
					t.Fatalf("the change's event: %s %s", e.ID, e.Cursor)
				}
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no event for the change in Jira at %s", v)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Jira's errors as connector errors; assignee, labels and due date; the
// key's UUID finds the issue from another session.
func TestErrorsAndFields(t *testing.T) {
	sim, team := seeded()
	call := caller(live(t, sim, jirasim.Token))
	code := func(err error) string {
		if ce := connectors.AsError(err); ce != nil {
			return ce.Code
		}
		return ""
	}
	if _, err := caller(live(t, sim, "bad"))("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Errorf("a bad key = %v, want auth", err)
	}
	if _, err := call("card.get", map[string]any{"id": "abc"}); code(err) != connectors.CodeNotFound {
		t.Errorf("an invalid id = %v, want notFound", err)
	}
	if _, err := call("card.get", map[string]any{"id": "99999"}); code(err) != connectors.CodeNotFound {
		t.Errorf("an unknown issue = %v, want notFound", err)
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
	raw, err := call("board.get", map[string]any{"id": team})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &b)
	if len(b.Lists) != 3 || len(b.Labels) != 1 || len(b.Members) != 2 || b.Lists[1].Name != "In Progress" {
		t.Fatalf("board.get: %+v", b)
	}
	raw, err = call("card.create", map[string]any{"key": "k1", "board": team, "list": b.Lists[1].ID, "title": "Fields", "description": "Steps",
		"assignees": []string{b.Members[1].ID, b.Members[0].ID}, "due": "2026-12-01T09:30:00Z", "labels": []string{"Launch"}})
	if err != nil {
		t.Fatal(err)
	}
	var c tracker.Card
	_ = json.Unmarshal(raw, &c)
	if c.Key != "k1" || c.List != b.Lists[1].ID || c.Description != "Steps" || len(c.Assignees) != 1 || c.Assignees[0] != b.Members[1].ID || c.Due != "2026-12-01" || len(c.Labels) != 1 {
		t.Fatalf("the created card: %+v", c)
	}
	raw, err = call("card.update", map[string]any{"id": c.ID, "version": c.Version, "set": map[string]any{"labels": []string{}, "assignees": []string{}, "due": "", "description": "Changed"}})
	if err != nil {
		t.Fatal(err)
	}
	var u tracker.Card
	_ = json.Unmarshal(raw, &u)
	if len(u.Labels) != 0 || len(u.Assignees) != 0 || u.Due != "" || u.Key != "k1" || u.Description != "Changed" {
		t.Fatalf("the updated card: %+v", u)
	}
	// another session (another process) finds the issue by its key
	raw, err = caller(live(t, sim, jirasim.Token))("card.create", map[string]any{"key": "k1", "board": team, "list": b.Lists[0].ID, "title": "Again"})
	var again tracker.Card
	_ = json.Unmarshal(raw, &again)
	if err != nil || again.ID != c.ID {
		t.Fatalf("a create with the same key from another session: %+v, %v", again, err)
	}
}

func TestType(t *testing.T) {
	if ps := connectors.CheckType(jira.Type(), func(ref string) (connectors.Contract, bool) {
		return tracker.Contract(), ref == tracker.Ref
	}); len(ps) > 0 {
		t.Fatal(ps)
	}
}
