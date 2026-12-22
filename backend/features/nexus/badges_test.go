package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Badges (forge 68j-2): a space's moderators and a community's owner make
// badges; an invite gives them on joining; moderators give and take them;
// nexus.badges shows a space's own badges and its community's with their
// holders, and nothing else; badges give no access.
func TestBadges(t *testing.T) {
	s := newStack(t)
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: ana, RoleID: authz.RoleAdmin, Resource: "tenant:1"}); err != nil {
		t.Fatal(err)
	}
	s.pol.Changed()
	s.ok(ana, "space.create", "beta", map[string]any{"name": "Beta"})
	s.ok(ana, "space.create", "ann", map[string]any{"name": "Announcements"})
	s.ok(bo, "space.create", "bos", map[string]any{"name": "Bo's"})
	s.ok(ana, "community.create", "ax", map[string]any{"name": "Axiom"})
	s.ok(ana, "community.setSpaces", "ax", map[string]any{"spaces": []string{"ann", "beta"}})
	until(t, "the spaces name their community", func() bool { return str(s.get(ana, nexus.EntitySpace, "beta"), "community") == "ax" })

	// Making them
	s.refused(bo, "badge.save", "tester", map[string]any{"name": "Beta tester", "space": "beta"}, "only those the space lets manage badges")
	s.refused(ana, "badge.save", "tester", map[string]any{"name": "Beta tester", "space": "beta", "community": "ax"}, "one space or one community")
	s.refused(ana, "badge.save", "tester", map[string]any{"name": "Beta tester", "space": "beta", "color": "pink"}, "a badge's color")
	s.refused(ana, "badge.save", "tester", map[string]any{"name": "", "space": "beta"}, "1 to 30 characters")
	s.ok(ana, "badge.save", "tester", map[string]any{"name": "Beta tester", "icon": "🧪", "color": "success", "space": "beta"})
	s.ok(ana, "badge.save", "staff", map[string]any{"name": "Staff", "community": "ax"})
	s.ok(bo, "badge.save", "bosb", map[string]any{"name": "Bo's friend", "space": "bos"})
	s.ok(ana, "badge.save", "tester", map[string]any{"name": "Beta tester", "color": "info"})
	until(t, "the badge changed", func() bool { return str(s.get(ana, nexus.EntityBadge, "tester"), "color") == "info" })

	// An invite gives them
	s.refused(ana, "invite.create", "beta", map[string]any{"email": "dee@outside.org", "badges": []string{"bosb"}}, "only its space's badges and its community's")
	s.refused(ana, "invite.create", "beta", map[string]any{"email": "dee@outside.org", "badges": []string{"nope"}}, "there is no such badge")
	s.ok(ana, "invite.create", "beta", map[string]any{"email": "dee@outside.org", "badges": []string{"tester", "staff"}})
	var invite string
	until(t, "the invite", func() bool {
		for _, r := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "beta"}) {
			invite = str(r, "_id")
		}
		return invite != ""
	})
	const dee = 50
	if res := s.asApp("invite.join", invite, map[string]any{"user": fmt.Sprint(dee), "email": "dee@outside.org"}); res.Common.Code >= 300 {
		t.Fatalf("join: %s %+v", res.Common.Message, res.Problems)
	}
	shown := func(as uint64, space string) string {
		b, _ := json.Marshal(s.query(as, "badges", map[string]any{"space": space}))
		return string(b)
	}
	until(t, "Dee's badges in Beta", func() bool {
		v := shown(ana, "beta")
		return strings.Contains(v, `"50":["tester","staff"]`) && strings.Contains(v, `"manage":true`)
	})
	if v := shown(ana, "ann"); strings.Contains(v, "tester") || !strings.Contains(v, `"50":["staff"]`) {
		t.Fatalf("Announcements shows the community's badge only: %s", v)
	}
	if v := shown(ana, "bos"); strings.Contains(v, "tester") || strings.Contains(v, "staff") {
		t.Fatalf("Bo's space shows its own badges only: %s", v)
	}
	if v := shown(bo, "beta"); strings.Contains(v, `"manage":true`) {
		t.Fatalf("Bo does not manage Beta's badges: %s", v)
	}

	// Given a channel of Beta, its space's badges
	var channel string
	for _, c := range s.find(ana, nexus.EntityChannel, map[string]any{"space": "beta"}) {
		channel = str(c, "_id")
	}
	if channel == "" {
		t.Fatal("no channel in Beta")
	}
	b, _ := json.Marshal(s.query(ana, "badges", map[string]any{"channel": channel}))
	if !strings.Contains(string(b), `"space":"beta"`) || !strings.Contains(string(b), "tester") {
		t.Fatalf("Beta's badges by its channel: %s", b)
	}

	// Giving and taking
	s.refused(ana, "badge.give", "tester", map[string]any{"user": "77"}, "not in the badge's space")
	s.refused(ana, "badge.give", "tester", map[string]any{"user": fmt.Sprint(dee)}, "already have this badge")
	s.refused(bo, "badge.take", "tester", map[string]any{"user": fmt.Sprint(dee)}, "only those the space lets manage badges")
	s.ok(ana, "badge.take", "tester", map[string]any{"user": fmt.Sprint(dee)})
	until(t, "taken", func() bool { return strings.Contains(shown(ana, "beta"), `"50":["staff"]`) })
	s.refused(ana, "badge.take", "tester", map[string]any{"user": fmt.Sprint(dee)}, "they do not have this badge")
	s.ok(ana, "badge.give", "tester", map[string]any{"user": fmt.Sprint(dee)})
	until(t, "given again", func() bool { return strings.Contains(shown(ana, "beta"), `"50":["tester","staff"]`) })

	// Deleting a badge draws it beside nobody
	s.ok(ana, "badge.delete", "staff", map[string]any{})
	until(t, "deleted", func() bool { v := shown(ana, "beta"); return !strings.Contains(v, "staff") })
}
