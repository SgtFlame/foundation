package authznodes

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// TestRoleHolders lists the people holding roles on a tenant: built-in
// roles by id, an app role as <app>:<role> or by the running app's own
// role id, without expired grants, agents, other tenants or people
// holding other roles; a person needs grant.read, an app does not.
func TestRoleHolders(t *testing.T) {
	gdb, err := db.Open(db.WithPath(t.TempDir() + "/app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, authz.Models()...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	authz.Contribute(reg)
	authz.ResourceTypes.Register(reg, authz.ResourceType{
		Descriptor: extensions.Descriptor{ID: "tenant"}, Parent: "app",
		Actions: []authz.Action{{Name: "read", Class: authz.ClassRead}},
	})
	pol := authz.NewPolicy(gdb, reg)
	prev := authz.Installed()
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(prev) })

	admin := authz.CustomRole{TenantID: 1, Name: "Infrastructure administrator", AppID: "infrastructure", AppRole: "administrator", Permissions: "[]"}
	other := authz.CustomRole{TenantID: 2, Name: "Infrastructure administrator", AppID: "infrastructure", AppRole: "administrator", Permissions: "[]"}
	for _, r := range []*authz.CustomRole{&admin, &other} {
		if err := gdb.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-time.Hour)
	grants := []authz.RoleGrant{
		{UserID: 7, RoleID: authz.RoleOwner, Resource: "tenant:1"},
		{UserID: 8, RoleID: authz.RoleEditor, Resource: "tenant:1"},
		{UserID: 9, RoleID: authz.RoleOwner, Resource: "tenant:1", ExpiresAt: &past},
		{UserID: 10, RoleID: admin.ID, Resource: "tenant:1"},
		{UserID: 11, RoleID: other.ID, Resource: "tenant:2"},
		{UserID: 7, RoleID: admin.ID, Resource: "tenant:1"},
		{AgentID: 12, RoleID: admin.ID, Resource: "tenant:1"},
		{UserID: 13, RoleID: authz.RoleOwner, Resource: "tenant:2"},
	}
	for i := range grants {
		if err := gdb.Create(&grants[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	pol.Changed()

	run := func(p features.Principal, owner string, roles any) ([]any, string) {
		x := &cognition.Exec{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: p}, Owner: owner}
		return roleHolders(x, cognition.Values{"roles": roles})
	}
	app := features.AppPrincipal(1, "infraops")
	users, why := run(app, "app:infraops", []any{"5", "infrastructure:administrator"})
	if why != "" || !slices.Equal(users, []any{"7", "10"}) {
		t.Fatalf("owners and administrators = %v %q, want [7 10]", users, why)
	}
	if users, _ := run(app, "app:infrastructure", []any{"administrator"}); !slices.Equal(users, []any{"7", "10"}) {
		t.Fatalf("the app's own role = %v, want [7 10]", users)
	}
	if users, _ := run(app, "app:infraops", "8"); !slices.Equal(users, []any{"8"}) {
		t.Fatalf("editors = %v, want [8]", users)
	}
	if users, _ := run(app, "app:infraops", []any{"nope", "999"}); len(users) != 0 {
		t.Fatalf("unknown roles = %v, want none", users)
	}
	if _, why := run(features.Principal{Kind: features.PrincipalUser, UserID: 8, TenantID: 1}, "", []any{"5"}); why == "" {
		t.Fatal("an editor without grant.read listed the owners")
	}
	if users, why := run(features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: 1}, "", []any{"5"}); why != "" || !slices.Equal(users, []any{"7"}) {
		t.Fatalf("the owner's own list = %v %q, want [7]", users, why)
	}
}
