package nexus_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/notifications"
)

// Forge 68c-2: joining by invite. Only the app joins people (once the join
// page checked their code); a personal invite only for its address, an
// open one only for its domains, revoked and used-up invites refused, the
// last use taken once under a race, approval waiting as requested until a
// moderator lets the person in, and leaving the last space taking a guest
// out of the tenant.
func TestJoins(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "jn", map[string]any{"name": "Beta", "private": true})
	s.ok(ana, "invite.create", "jn", map[string]any{"email": "guest@outside.org"})
	s.ok(ana, "invite.create", "jn", map[string]any{"kind": "open", "domains": []string{"school.edu"}})
	s.ok(ana, "invite.create", "jn", map[string]any{"kind": "open", "approval": true})
	s.ok(ana, "invite.create", "jn", map[string]any{"kind": "open", "maxUses": 1})
	inv := map[string]string{}
	until(t, "four invites", func() bool {
		for _, r := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "jn"}) {
			switch {
			case str(r, "kind") == "personal":
				inv["personal"] = str(r, "_id")
			case strings.Contains(string(r["domains"]), "school.edu"):
				inv["school"] = str(r, "_id")
			case str(r, "approval") == "true":
				inv["approval"] = str(r, "_id")
			default:
				inv["open"] = str(r, "_id")
			}
		}
		return len(inv) == 4
	})
	join := func(invite string, user uint64, email string) (bool, string) {
		res := s.asApp("invite.join", invite, map[string]any{"user": fmt.Sprint(user), "email": email})
		msg := res.Common.Message
		for _, p := range res.Problems {
			msg += " " + p.Message
		}
		return res.Common.Code < 300, msg
	}
	refused := func(invite string, user uint64, email, want string) {
		t.Helper()
		if ok, msg := join(invite, user, email); ok || !strings.Contains(msg, want) {
			t.Fatalf("join %s as %d <%s>: ok %v %q, want %q", invite, user, email, ok, msg, want)
		}
	}
	joined := func(invite string, user uint64, email string) {
		t.Helper()
		if ok, msg := join(invite, user, email); !ok {
			t.Fatalf("join %s as %d <%s>: %s", invite, user, email, msg)
		}
	}

	member := func(u uint64) bool {
		return authz.HasRole(t.Context(), user(u).Principal, "spaceMember", "jn")
	}

	// Only the app joins
	s.refused(ana, "invite.join", inv["open"], map[string]any{"user": "50", "email": "x@y.org"}, "only the app joins people")

	// A personal invite, for its address alone, used once
	refused(inv["personal"], 50, "other@outside.org", "for another email address")
	joined(inv["personal"], 50, "guest@outside.org")
	m := s.get(ana, nexus.EntitySpaceMember, "jn-50")
	if str(m, "role") != "writer" || str(m, "status") != "active" || str(m, "invite") != inv["personal"] {
		t.Fatalf("the guest's membership: %s", m)
	}
	until(t, "the guest a space member", func() bool { return member(50) })
	until(t, "the use counted", func() bool { return str(s.get(ana, nexus.EntityInvite, inv["personal"]), "uses") == "1" })
	joined(inv["personal"], 50, "guest@outside.org") // already in: nothing taken
	refused(inv["personal"], 51, "guest@outside.org", "used up")

	// An open invite for one domain
	refused(inv["school"], 52, "kid@gmail.com", "only for addresses at school.edu")
	joined(inv["school"], 52, "kid@school.edu")

	// Approval: waiting as requested, the moderators notified, let in
	joined(inv["approval"], 53, "maya@outside.org")
	if m := s.get(ana, nexus.EntitySpaceMember, "jn-53"); str(m, "status") != "requested" {
		t.Fatalf("waiting: %s", m)
	}
	if member(53) {
		t.Fatal("a person waiting is a space member")
	}
	until(t, "Ana asked", func() bool {
		v, _, fail := s.subs.Once(user(ana), notifications.MineQuery, []byte("{}"))
		if fail != nil {
			t.Fatal(fail.Message)
		}
		b, _ := json.Marshal(v)
		return strings.Contains(string(b), "Someone asks to join Beta")
	})
	s.refused(cy, "space.approve", "jn", map[string]any{"user": "53"}, "")
	s.ok(ana, "space.approve", "jn", map[string]any{"user": "53"})
	until(t, "Maya let in", func() bool { return member(53) })
	if m := s.get(ana, nexus.EntitySpaceMember, "jn-53"); str(m, "status") != "active" {
		t.Fatalf("let in: %s", m)
	}

	// The last use taken once by two joiners at the same moment
	var wg sync.WaitGroup
	oks := make(chan bool, 2)
	for _, u := range []uint64{60, 61} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, _ := join(inv["open"], u, fmt.Sprintf("p%d@outside.org", u))
			oks <- ok
		}()
	}
	wg.Wait()
	close(oks)
	n := 0
	for ok := range oks {
		if ok {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d joiners took the last use", n)
	}

	// Revoked
	s.ok(ana, "invite.revoke", inv["school"], nil)
	refused(inv["school"], 54, "teacher@school.edu", "revoked")

	// Leaving the last space takes a guest out of the tenant; a member stays
	s.ok(ana, "space.removeMember", "jn", map[string]any{"user": "52"})
	until(t, "the guest out of the tenant", func() bool { _, ok := s.left.Load(uint64(52)); return ok })
	if _, ok := s.left.Load(uint64(50)); ok {
		t.Fatal("a guest still in the space left the tenant")
	}
}

// Forge 68c-2: a guest's message carries standing guest, so a channel's
// agents weigh it as an outsider's; a member's carries none.
func TestGuestStanding(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "gs", map[string]any{"name": "Open"})
	s.ok(ana, "space.addMember", "gs", map[string]any{"user": fmt.Sprint(cy), "role": "writer"})
	until(t, "Cy in general", func() bool {
		return len(s.find(ana, nexus.EntityMember, map[string]any{"channel": "gs-general", "user": fmt.Sprint(cy)})) > 0
	})
	s.ok(ana, "message.post", "m-member", map[string]any{"channel": "gs-general", "text": "hello"})
	args := user(cy)
	args.Principal.Guest = true
	raw, _ := json.Marshal(map[string]any{"channel": "gs-general", "text": "hi, I am new"})
	if res := s.bus.Execute(bus.Request{ServiceArgs: args, ID: "guest-post", Type: "nexus.message.post", Target: "m-guest", Args: raw}); res.Common.Code >= 300 {
		t.Fatalf("the guest's post: %s %+v", res.Common.Message, res.Problems)
	}
	if got := str(s.get(ana, nexus.EntityMessage, "m-guest"), "standing"); got != "guest" {
		t.Fatalf("the guest's standing: %q", got)
	}
	if got := s.get(ana, nexus.EntityMessage, "m-member")["standing"]; got != nil {
		t.Fatalf("a member's standing: %s", got)
	}
}
