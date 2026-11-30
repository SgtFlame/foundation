package connections

import (
	gotesting "testing"
	"time"
)

// A registration renews at the time its registrar named, else a
// RenewBefore ahead of its expiry (forge 26i: Graph's hour-long chat
// subscriptions would otherwise renew on every pass).
func TestRenewDue(t *gotesting.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	hour := &HookState{Registered: true, Expires: now.Add(time.Hour), Renew: now.Add(45 * time.Minute)}
	if renewDue(hour, now) || !renewDue(hour, now.Add(45*time.Minute)) {
		t.Fatal("an hour's registration renews at its renew time")
	}
	week := &HookState{Registered: true, Expires: now.Add(7 * 24 * time.Hour)}
	if renewDue(week, now) || !renewDue(week, now.Add(6*24*time.Hour+time.Minute)) {
		t.Fatal("a week's registration renews a day ahead")
	}
	if renewDue(&HookState{Registered: true}, now) {
		t.Fatal("a registration that never expires is never renewed")
	}
	// done reads the real time: a registration renewing an hour from now
	later := &HookState{Registered: true, Expires: time.Now().Add(2 * time.Hour), Renew: time.Now().Add(time.Hour)}
	if !done(later, &HookState{URL: later.URL, Events: later.Events}) || done(later, &HookState{URL: "x"}) {
		t.Fatal("done")
	}
}
