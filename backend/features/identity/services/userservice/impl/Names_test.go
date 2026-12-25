package impl

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/services/userservice"
)

// Forge 099-064: in the global tenant, Names names its guests and those who
// hold a role there without having joined, and nobody else; another tenant
// names only its own members, whatever roles are held elsewhere.
func TestNamesInTheGlobalTenant(t *testing.T) {
	const g = features.GlobalTenantID
	ctx := context.Background()
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, append(identity.Models(), authz.Models()...)...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	authz.Contribute(reg)
	identity.ContributeAccess(reg)
	authz.ContributedRoles.Register(reg, authz.ContributedRole{Descriptor: extensions.Descriptor{ID: "nexus.globalAdmin", Source: "nexus"}, Role: authz.GlobalSpacesAdmin()})
	pol := authz.NewPolicy(gdb, reg)
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })
	for _, row := range []any{
		&identity.Tenant{Model: db.Model{ID: 1}, Name: "Northwind"}, &identity.Tenant{Model: db.Model{ID: g}, Name: "Axiom"},
		&identity.User{Model: db.Model{ID: 7}, Username: "claude", DisplayName: "Claude", PasswordHash: "x"},
		&identity.User{Model: db.Model{ID: 8}, Username: "gil", DisplayName: "Gil Moreau", PasswordHash: "x"},
		&identity.User{Model: db.Model{ID: 9}, Username: "ana", DisplayName: "Ana Lima", PasswordHash: "x"},
		&identity.Membership{TenantID: 1, UserID: 9},
		&identity.Membership{TenantID: g, UserID: 8, Kind: identity.KindGuest},
	} {
		if err := gdb.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pol.Grant(ctx, nil, authz.GrantArgs{UserID: 7, RoleID: authz.RoleGlobalSpacesAdmin, Resource: "tenant:2"}); err != nil {
		t.Fatal(err)
	}
	s := newService(WithDB(gdb))
	names := func(tenant uint64) map[string]userservice.Name {
		t.Helper()
		resp := s.Names(userservice.NamesArgs{ServiceArgs: features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipalFor(tenant, "record")}, IDs: []uint64{7, 8, 9}})
		if resp.Common.Code != 200 {
			t.Fatalf("names in tenant %d: %+v", tenant, resp.Common)
		}
		return resp.Users
	}
	if got := names(g); len(got) != 2 || got["7"].DisplayName != "Claude" || got["8"].DisplayName != "Gil Moreau" {
		t.Errorf("the global tenant names %+v, want its administrator and its guest", got)
	}
	if got := names(1); len(got) != 1 || got["9"].DisplayName != "Ana Lima" {
		t.Errorf("tenant 1 names %+v, want its member alone", got)
	}
}
