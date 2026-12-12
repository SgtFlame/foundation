package nexus_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"gorm.io/gorm"
)

// Forge 68d-1: a guest let into a space reaches its channels through the
// channelGuest role onGuestMember grants per channel, and loses it when
// they leave; a member is given none.
func TestGuestChannelAccess(t *testing.T) {
	const gil = uint64(31) // a guest of tenant 1
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) {
		return tenant == 1 && user == gil, nil
	})
	t.Cleanup(func() { authz.SetGuests(nil) })
	s := newStack(t)
	s.ok(ana, "space.create", "gc", map[string]any{"name": "Beta"})
	s.ok(ana, "space.addMember", "gc", map[string]any{"user": fmt.Sprint(gil), "role": "writer"})
	s.ok(ana, "space.addMember", "gc", map[string]any{"user": fmt.Sprint(bo), "role": "writer"})
	guest := user(gil).Principal
	guest.Guest = true
	until(t, "Gil's channel role", func() bool { return authz.HasRole(t.Context(), guest, "channelGuest", "gc-general") })
	if authz.HasRole(t.Context(), user(bo).Principal, "channelGuest", "gc-general") {
		t.Fatal("a member was given the guests' channel role")
	}
	if len(s.find(ana, nexus.EntityMember, map[string]any{"channel": "gc-general", "user": fmt.Sprint(gil)})) == 0 {
		t.Fatal("Gil is not in general")
	}
	s.ok(ana, "space.removeMember", "gc", map[string]any{"user": fmt.Sprint(gil)})
	until(t, "Gil's channel role taken", func() bool { return !authz.HasRole(t.Context(), guest, "channelGuest", "gc-general") })
}
