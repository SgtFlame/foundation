package impl

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/subscribe"
)

// seen is what one open subscription was sent.
type seen struct {
	shots  chan any
	failed chan features.ServiceResponse
}

func (s seen) Snapshot(data any, _ live.Position)   { s.shots <- data }
func (s seen) Change(live.Delta, live.Position)     {}
func (s seen) Failed(resp features.ServiceResponse) { s.failed <- resp }

// An open query runs again when its reader's access changes, whatever
// changed it, does not when only somebody else's does, and ends when its
// reader may no longer read it (forge 88f).
func TestAccessChangesRunQueriesAgain(t *testing.T) {
	f := setup(t)
	fin, roles := f.group("Finance")
	f.ok(f.gives(1, fin.ID, groupservice.Access{RoleID: roles["Reader"], App: "billing", AppRole: "viewer"},
		groupservice.Access{RoleID: roles["Manager"], App: "billing", AppRole: "manager"}))
	const ceo, cfo = 10, 11

	reg := extensions.NewRegistry()
	running := make(chan int, 100) // +1 when a run starts, -1 when it ends
	query := func(id, action string) {
		live.Queries.Register(reg, live.Query{Descriptor: extensions.Descriptor{ID: id}, Action: action,
			Resource: func(features.Principal, json.RawMessage) string { return "tenant:5/app:billing/entity:bill" },
			Run: func(fe live.Feed) error {
				running <- 1
				defer func() { running <- -1 }()
				fe.Snapshot(f.may(fe.Args().Principal.UserID, "update", "billing/entity:bill"), nil)
				<-fe.Context().Done()
				return errors.New("a run that access ended does not fail the subscription")
			}})
	}
	query("may", "")
	query("bills", "record.read")
	subs := subscribe.New(nil, reg)
	open := func(user uint64, q string) seen {
		t.Helper()
		s := seen{shots: make(chan any, 10), failed: make(chan features.ServiceResponse, 1)}
		args := as(user)
		args.Ctx = t.Context()
		if r := subs.Open(subscribe.OpenArgs{ServiceArgs: args, Query: q, Sink: s}); r != nil {
			t.Fatalf("%s did not open: %s", q, r.Message)
		}
		return s
	}
	want := func(s seen, may bool) {
		t.Helper()
		select {
		case got := <-s.shots:
			if got != may {
				t.Fatalf("the snapshot says %v, want %v", got, may)
			}
		case r := <-s.failed:
			t.Fatalf("failed: %s", r.Message)
		case <-time.After(5 * time.Second):
			t.Fatal("the query did not run")
		}
	}
	quiet := func(s seen) {
		t.Helper()
		select {
		case got := <-s.shots:
			t.Fatalf("the query ran again: %v", got)
		case <-time.After(500 * time.Millisecond):
		}
	}

	s, other := open(ceo, "may"), open(cfo, "may")
	want(s, false)
	want(other, false)

	// Into the group as its manager, then its role, then the group's access
	f.ok(f.put(1, fin.ID, ceo, roles["Manager"]))
	want(s, true)
	f.ok(f.put(1, fin.ID, ceo, roles["Reader"]))
	want(s, false)
	quiet(other)
	f.ok(f.gives(1, fin.ID, groupservice.Access{RoleID: roles["Reader"], App: "billing", AppRole: "manager"}))
	want(s, true)
	quiet(other)
	quiet(s) // once for each change

	// A query that needs the access ends with it
	bills := open(ceo, "bills")
	want(bills, true)
	f.ok(f.put(1, fin.ID, ceo, 0))
	want(s, false)
	select {
	case r := <-bills.failed:
		if r.Code != authz.Status {
			t.Errorf("it ended with %d, want %d", r.Code, authz.Status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the query stayed open without access")
	}
	// Each run ended before the next began
	for n, left := 0, len(running); left > 0; left-- {
		if n += <-running; n < 0 || n > 3 {
			t.Fatalf("%d runs at once", n)
		}
	}
}
