package impl

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/authzservice"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// The global tenant has no members, so a Super Administrator gives and
// takes its Global spaces administrator role from their own tenant (forge
// 77b-3); an Owner does not, no other role is given there, and only a
// member of some tenant gets it.
func TestGlobalSpacesAdministrator(t *testing.T) {
	gdb, err := db.Open(db.WithPath(t.TempDir() + "/app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, authz.Models()...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	authz.Contribute(reg)
	authz.ContributedRoles.Register(reg, authz.ContributedRole{Descriptor: extensions.Descriptor{ID: "globalSpaces"}, Role: authz.GlobalSpacesAdmin()})
	pol := authz.NewPolicy(gdb, reg)
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })
	authz.SetMembersAnywhere(func(_ context.Context, user uint64) bool { return user < 10 })
	t.Cleanup(func() { authz.SetMembersAnywhere(nil) })
	const super, owner, claude, stranger = 1, 2, 3, 30
	for _, g := range []authz.GrantArgs{{UserID: super, RoleID: authz.RoleSuperAdmin, Resource: "app"}, {UserID: owner, RoleID: authz.RoleOwner, Resource: "tenant:1"}} {
		if _, err := pol.Grant(t.Context(), nil, g); err != nil {
			t.Fatal(err)
		}
	}
	s := newService(WithPolicy(pol), WithMembers(func(uint64, uint64) (bool, error) { return false, nil }))
	as := func(user uint64) features.ServiceArgs {
		return features.ServiceArgs{Ctx: t.Context(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: user, TenantID: 1}}
	}
	grant := func(by, to, role uint64, on string) authzservice.GrantResponse {
		return s.Grant(authzservice.GrantArgs{ServiceArgs: as(by), UserID: to, RoleID: role, Resource: on})
	}
	for _, c := range []struct {
		by, to, role uint64
		on           string
		code         uint16
	}{
		{owner, claude, authz.RoleGlobalSpacesAdmin, "tenant:2", 404},
		{super, claude, authz.RoleEditor, "tenant:2", 400},
		{super, stranger, authz.RoleGlobalSpacesAdmin, "tenant:2", 400},
		{super, claude, authz.RoleGlobalSpacesAdmin, "tenant:4", 404},
		{super, claude, authz.RoleGlobalSpacesAdmin, "tenant:2/volume:7", 404},
	} {
		if got := grant(c.by, c.to, c.role, c.on).Common; got.Code != c.code {
			t.Errorf("%+v: %d %s", c, got.Code, got.Message)
		}
	}
	g := grant(super, claude, authz.RoleGlobalSpacesAdmin, "tenant:2")
	if g.Common.Code != 200 {
		t.Fatalf("%+v", g.Common)
	}
	holders := func(by uint64) int {
		r := s.Grants(authzservice.GrantsArgs{ServiceArgs: as(by), RoleID: authz.RoleGlobalSpacesAdmin})
		if r.Common.Code != 200 {
			t.Fatalf("%+v", r.Common)
		}
		return len(r.Grants)
	}
	if holders(super) != 1 || holders(owner) != 0 {
		t.Errorf("%d and %d holders", holders(super), holders(owner))
	}
	if r := s.Revoke(authzservice.RevokeArgs{ServiceArgs: as(owner), GrantID: g.Grant.ID}); r.Common.Code != 404 {
		t.Errorf("an Owner took it: %+v", r.Common)
	}
	if r := s.Revoke(authzservice.RevokeArgs{ServiceArgs: as(super), GrantID: g.Grant.ID}); r.Common.Code != 200 || holders(super) != 0 {
		t.Errorf("not taken: %+v", r.Common)
	}
}
