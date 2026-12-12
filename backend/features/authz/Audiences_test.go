package authz

import (
	"context"
	"slices"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
)

// Forge 68a-2: the tenant roles a person holds on the tenant itself, for
// audiences; grants below the tenant and guests do not count.
func TestTenantRoles(t *testing.T) {
	ctx := context.Background()
	pol := testPolicy(t)
	Install(pol)
	t.Cleanup(func() { Install(nil) })
	for _, g := range []GrantArgs{
		{UserID: 5, RoleID: RoleEditor, Resource: "tenant:1"},
		{UserID: 5, RoleID: RoleViewer, Resource: "tenant:1/volume:9"},
		{UserID: 5, RoleID: RoleModerator, Resource: "tenant:2"},
	} {
		if _, err := pol.Grant(ctx, nil, g); err != nil {
			t.Fatal(err)
		}
	}
	p := features.Principal{Kind: features.PrincipalUser, UserID: 5, TenantID: 1}
	if got := TenantRoles(ctx, p); !slices.Equal(got, []string{"8"}) {
		t.Fatalf("tenant roles: %v", got)
	}
	if !HoldsRole(ctx, p, "role:8") || !HoldsRole(ctx, p, "8") || HoldsRole(ctx, p, "role:9") || HoldsRole(ctx, p, "") {
		t.Fatal("HoldsRole")
	}
	if !IsMember(p) {
		t.Fatal("a user is a member")
	}
	g := p
	g.Guest = true
	if TenantRoles(ctx, g) != nil || HoldsRole(ctx, g, "role:8") || IsMember(g) {
		t.Fatal("a guest holds tenant roles for audiences")
	}
	if IsMember(features.AppPrincipal(1, "nexus")) || TenantRoles(ctx, features.AppPrincipal(1, "nexus")) != nil {
		t.Fatal("an app is a member")
	}
}
