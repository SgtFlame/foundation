package identity

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// Forge 68e-1: the global tenant's row is made once, its administrator
// role given to the root tenant's Owners, and a members audience there is
// every member of some tenant.
func TestGlobalTenant(t *testing.T) {
	ctx := context.Background()
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, append(Models(), authz.Models()...)...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	authz.Contribute(reg)
	ContributeAccess(reg)
	authz.ContributedRoles.Register(reg, authz.ContributedRole{Descriptor: extensions.Descriptor{ID: "nexus.globalAdmin", Source: "nexus"}, Role: authz.GlobalSpacesAdmin()})
	pol := authz.NewPolicy(gdb, reg)
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })
	for _, u := range []User{{Model: db.Model{ID: 1}, Username: "root"}, {Model: db.Model{ID: 7}, Username: "ops"}, {Model: db.Model{ID: 8}, Username: "gil"}} {
		u.PasswordHash = "x"
		if err := gdb.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []Membership{{TenantID: 1, UserID: 1}, {TenantID: features.RootTenantID, UserID: 7}, {TenantID: 1, UserID: 8, Kind: KindGuest}} {
		if err := gdb.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []authz.GrantArgs{{UserID: 1, RoleID: authz.RoleSuperAdmin, Resource: authz.OnApp}, {UserID: 7, RoleID: authz.RoleOwner, Resource: "tenant:3"}} {
		if _, err := pol.Grant(ctx, nil, g); err != nil {
			t.Fatal(err)
		}
	}

	made, err := EnsureGlobalTenant(ctx, gdb, "")
	if err != nil || !made {
		t.Fatalf("made %v: %v", made, err)
	}
	if made, err := EnsureGlobalTenant(ctx, gdb, "Acme Cloud"); err != nil || made {
		t.Fatalf("a second call made %v: %v", made, err)
	}
	var tn Tenant
	if err := gdb.First(&tn, features.GlobalTenantID).Error; err != nil || tn.Name != "Acme Cloud" {
		t.Fatalf("the global tenant is %+v: %v", tn, err)
	}
	holds := func(u uint64) bool {
		grants, _ := pol.GrantsOf(u)
		return slices.ContainsFunc(grants, func(g authz.RoleGrant) bool {
			return g.RoleID == authz.RoleGlobalSpacesAdmin && g.Resource == "tenant:2"
		})
	}
	if !holds(7) || holds(1) {
		t.Fatalf("the root tenant's Owner holds the role: %v; the Super Administrator: %v", holds(7), holds(1))
	}
	// A pinned role is refused off its tenant
	if _, err := pol.Grant(ctx, nil, authz.GrantArgs{UserID: 1, RoleID: authz.RoleGlobalSpacesAdmin, Resource: "tenant:1"}); err == nil {
		t.Fatal("the role was granted on tenant 1")
	}

	anywhere := MembersAnywhere(gdb)
	if !anywhere(ctx, 1) || !anywhere(ctx, 7) || anywhere(ctx, 8) || anywhere(ctx, 99) {
		t.Fatalf("members anywhere: 1 %v, 7 %v, guest 8 %v, nobody %v", anywhere(ctx, 1), anywhere(ctx, 7), anywhere(ctx, 8), anywhere(ctx, 99))
	}
}
