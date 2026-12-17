package nexus_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	groupimpl "github.com/SgtFlame/foundation/backend/features/authz/services/groupservice/impl"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 88e: a space's audiences name a group or one of its roles. Those
// in the group read and write as it says, and who leaves the group leaves
// the space at once, without waiting for the hourly sweep.
func TestGroupAudiences(t *testing.T) {
	s := newStack(t)
	groups := groupimpl.New(func() groupimpl.Deps {
		return groupimpl.Deps{Policy: s.pol, Changed: func(ctx context.Context, tenant uint64) {
			if err := s.jobs.Fire(features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(tenant)}, nexus.AppID, "onAudienceSweep"); err != nil {
				t.Error(err)
			}
		}}
	})
	if _, err := s.pol.Grant(t.Context(), nil, authz.GrantArgs{UserID: ana, RoleID: authz.RoleOwner, Resource: "tenant:1"}); err != nil {
		t.Fatal(err)
	}
	as := features.ServiceArgs{Ctx: t.Context(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: ana, TenantID: 1}}
	made := groups.Save(groupservice.SaveArgs{ServiceArgs: as, TenantID: 1, Name: "Finance"})
	if made.Common.Code >= 300 {
		t.Fatal(made.Common)
	}
	role := map[string]uint64{}
	for _, r := range made.Group.Roles {
		role[r.Name] = r.ID
	}
	put := func(user, as2 uint64) {
		t.Helper()
		if r := groups.SetMembers(groupservice.SetMembersArgs{ServiceArgs: as, TenantID: 1, GroupID: made.Group.ID, Members: []groupservice.Member{{UserID: user, RoleID: as2}}}); r.Common.Code >= 300 {
			t.Fatal(r.Common)
		}
	}
	put(bo, role["Manager"])
	put(cy, role["Reader"])

	names := map[string]int{}
	for _, c := range authz.TenantRoleChoices(t.Context(), 1) {
		names[c.Name] = c.People
	}
	if names["Finance group"] != 2 || names["Finance group: Manager"] != 1 || names["Finance group: Member"] != 0 {
		t.Errorf("the choices are %v", names)
	}

	// The whole group reads, its managers write
	s.ok(ana, "space.create", "fin", map[string]any{"name": "Finance", "private": true})
	s.ok(ana, "space.setAudiences", "fin", map[string]any{"audiences": []any{
		map[string]any{"who": fmt.Sprint("role:", made.Group.ID), "role": "viewer"},
		map[string]any{"who": fmt.Sprint("role:", role["Manager"]), "role": "writer"}}})
	for _, u := range []uint64{bo, cy} {
		until(t, "the group sees the space", func() bool { return s.get(u, nexus.EntitySpace, "fin") != nil })
		s.ok(u, "space.join", "fin", map[string]any{})
		until(t, "they are in general", func() bool { return s.get(u, nexus.EntityChannel, "fin-general") != nil })
	}
	s.ok(bo, "message.post", "m-bo", map[string]any{"channel": "fin-general", "text": "the books are closed"})
	s.refused(cy, "message.post", "m-cy", map[string]any{"channel": "fin-general", "text": "hi"}, "only the space's writers start messages")

	// Cy becomes a manager and writes; Bo leaves the group, and the space
	put(cy, role["Manager"])
	s.ok(cy, "message.post", "m-cy-2", map[string]any{"channel": "fin-general", "text": "my turn"})
	put(bo, 0)
	until(t, "Bo has left the space", func() bool {
		return s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("fin-", bo)) == nil && s.get(bo, nexus.EntityChannel, "fin-general") == nil
	})
	if s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("fin-", cy)) == nil {
		t.Error("Cy, still in the group, is out of the space")
	}
}
