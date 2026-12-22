package maintenance_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/live/subscribe"
	"github.com/SgtFlame/foundation/backend/features/maintenance"
	"github.com/nats-io/nats.go/jetstream"
)

type sink chan maintenance.Result

func (s sink) Snapshot(data any, _ live.Position) {
	raw, _ := json.Marshal(data)
	s.put(raw)
}
func (s sink) Change(d live.Delta, _ live.Position) { s.put(d.Value) }
func (s sink) Failed(r features.ServiceResponse)    { panic(r.Message) }
func (s sink) put(raw json.RawMessage) {
	var r maintenance.Result
	_ = json.Unmarshal(raw, &r)
	s <- r
}

func (s sink) next(t *testing.T) maintenance.Result {
	t.Helper()
	select {
	case r := <-s:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("nothing arrived")
		return maintenance.Result{}
	}
}

// TestNoticeReachesEveryone: a member of any tenant and a guest whose
// session names none see a notice, its end, and its running out.
func TestNoticeReachesEveryone(t *testing.T) {
	srv := natsd.StartTest(t)
	reg := extensions.NewRegistry()
	maintenance.Contribute(reg, func() jetstream.JetStream { return srv.JS() })
	p := project.New(srv.JS(), reg)
	t.Cleanup(p.Close)
	subs := subscribe.New(p, reg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sinks := map[string]sink{}
	for name, who := range map[string]features.Principal{
		"a member":         features.LocalPrincipal(),
		"another tenant's": {Kind: features.PrincipalUser, UserID: 77, TenantID: 42},
		"a guest":          {Kind: features.PrincipalUser, UserID: 78, Guest: true},
	} {
		s := make(sink, 10)
		if fail := subs.Open(subscribe.OpenArgs{ServiceArgs: features.ServiceArgs{Ctx: ctx, Principal: who}, Query: maintenance.Query, Sink: s}); fail != nil {
			t.Fatalf("%s: %s", name, fail.Message)
		}
		if r := s.next(t); r.Notice != nil || r.Now.IsZero() {
			t.Fatalf("%s starts with %+v", name, r)
		}
		sinks[name] = s
	}
	now := time.Now().UTC()
	n := &maintenance.Notice{ID: "a", Reason: "backup", StartsAt: now.Add(5 * time.Minute), ExpectedSeconds: 10}
	keep := func(n *maintenance.Notice, at time.Time) {
		t.Helper()
		if err := maintenance.Keep(ctx, srv.JS(), n, at); err != nil {
			t.Fatal(err)
		}
	}
	keep(n, now)
	for name, s := range sinks {
		if r := s.next(t); r.Notice == nil || r.Notice.ID != "a" {
			t.Fatalf("%s got %+v", name, r)
		}
	}
	keep(nil, now.Add(time.Second))
	for name, s := range sinks {
		if r := s.next(t); r.Notice != nil {
			t.Fatalf("%s still has %+v", name, r.Notice)
		}
	}
	// The announcement arriving again after the end does not bring it back;
	// one that runs out in a moment goes by itself
	keep(n, now)
	keep(&maintenance.Notice{ID: "b", Reason: "deploy", StartsAt: now.Add(1500*time.Millisecond - maintenance.Grace), ExpectedSeconds: 1}, now.Add(2*time.Second))
	for name, s := range sinks {
		if r := s.next(t); r.Notice == nil || r.Notice.ID != "b" {
			t.Fatalf("%s got %+v", name, r)
		}
		if r := s.next(t); r.Notice != nil {
			t.Fatalf("%s: a notice nobody cleared stayed", name)
		}
	}
}

func TestCheck(t *testing.T) {
	now := time.Now()
	good := maintenance.Notice{ID: "a", Reason: "deploy", StartsAt: now.Add(time.Minute), ExpectedSeconds: 60}
	if err := good.Check(now); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*maintenance.Notice){
		"no id":          func(n *maintenance.Notice) { n.ID = "" },
		"unknown reason": func(n *maintenance.Notice) { n.Reason = "party" },
		"no start":       func(n *maintenance.Notice) { n.StartsAt = time.Time{} },
		"far away":       func(n *maintenance.Notice) { n.StartsAt = now.Add(25 * time.Hour) },
		"no length":      func(n *maintenance.Notice) { n.ExpectedSeconds = 0 },
		"too long":       func(n *maintenance.Notice) { n.ExpectedSeconds = 7201 },
		"long message":   func(n *maintenance.Notice) { n.Message = strings.Repeat("x", 301) },
	} {
		n := good
		change(&n)
		if n.Check(now) == nil {
			t.Errorf("%s was taken", name)
		}
	}
}
