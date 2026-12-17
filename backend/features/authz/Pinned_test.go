package authz

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// TestGrantBesidePinnedType: a type held only in one tenant does not stop
// built-in roles from being granted in the others, and still counts in its
// own (found by forge 88's walk).
func TestGrantBesidePinnedType(t *testing.T) {
	ctx := context.Background()
	pol := testPolicy(t)
	ResourceTypes.Register(pol.registry, ResourceType{
		Descriptor: extensions.Descriptor{ID: "infra"}, Parent: "tenant", Tenant: 3,
		Actions: []Action{{Name: "read", Class: ClassRead}, {Name: "write", Class: ClassWrite}},
	})
	for _, g := range []GrantArgs{
		{UserID: 1, RoleID: RoleSuperAdmin, Resource: "app"}, {UserID: 2, RoleID: RoleAdmin, Resource: "tenant:1"},
		{UserID: 3, RoleID: RoleViewer, Resource: "tenant:1"},
	} {
		if _, err := pol.Grant(ctx, nil, g); err != nil {
			t.Fatal(err)
		}
	}
	roles, err := pol.Roles()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		user, tenant, role uint64
		allowed            bool
	}{
		{1, 1, RoleOwner, true}, {1, 1, RoleEditor, true}, {1, 3, RoleOwner, false}, /* held by a grant in tenant 3 only */
		{2, 1, RoleEditor, true}, {2, 1, RoleOwner, false}, {2, 3, RoleEditor, false}, {3, 1, RoleViewer, false},
	} {
		p := features.Principal{Kind: features.PrincipalUser, UserID: c.user, TenantID: c.tenant}
		if d := pol.MayGrant(ctx, p, roles[c.role], Resource("tenant", c.tenant)); d.Allowed != c.allowed {
			t.Errorf("user %d grants %s in tenant %d: %v (%s)", c.user, roles[c.role].Name, c.tenant, d.Allowed, d.Reason)
		}
	}
	// The grant gives nothing of the pinned type here
	if pol.Explain(ctx, features.Principal{Kind: features.PrincipalUser, UserID: 2, TenantID: 1}, "infra.write", "tenant:1").Allowed {
		t.Error("an administrator of tenant 1 holds the pinned type there")
	}
}
