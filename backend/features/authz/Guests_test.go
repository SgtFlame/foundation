package authz

import (
	"context"
	"errors"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"gorm.io/gorm"
)

// A guest (forge 26j-4a) may be granted a tenant's ordinary roles and an
// app's roles meant for guests, never Owner, Administrator or another app
// role; a member, or the same person in another tenant, may be granted
// anything; MarkGuest marks a guest's principal.
func TestGuests(t *testing.T) {
	ctx := context.Background()
	pol := testPolicy(t)
	SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) {
		return tenant == 1 && user == 7, nil
	})
	t.Cleanup(func() { SetGuests(nil) })
	ids, err := pol.SyncAppRoles(ctx, 1, "docs", []AppRole{
		{ID: "editor", Name: "Docs editor", Permissions: []string{"app:docs/entity:doc/record.update"}},
		{ID: "guest", Name: "Docs guest", Permissions: []string{"app:docs/entity:doc/record.read"}, Guests: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		user, role uint64
		resource   string
		refused    bool
	}{
		{7, RoleEditor, "tenant:1/volume:3", false},
		{7, RoleViewer, "tenant:1", false},
		{7, RoleOwner, "tenant:1", true},
		{7, RoleAdmin, "tenant:1", true},
		{7, ids["editor"], "tenant:1/app:docs/entity:doc/record:9", true},
		{7, ids["guest"], "tenant:1/app:docs/entity:doc/record:9", false},
		{8, RoleOwner, "tenant:1", false},
		{8, ids["editor"], "tenant:1/app:docs/entity:doc/record:9", false},
	} {
		_, err := pol.Grant(ctx, nil, GrantArgs{UserID: c.user, RoleID: c.role, Resource: c.resource})
		if refused := errors.Is(err, ErrGuestRole); refused != c.refused || (!c.refused && err != nil) {
			t.Errorf("granting role %d on %s to %d: %v", c.role, c.resource, c.user, err)
		}
	}
	if roles, _ := pol.Roles(); !roles[ids["guest"]].Guests || roles[ids["editor"]].Guests || !GuestMay(roles[RoleEditor]) || GuestMay(roles[RoleSuperAdmin]) {
		t.Error("which roles a guest may hold")
	}
	if p := MarkGuest(ctx, features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: 1}); !p.Guest {
		t.Error("a guest's principal is not marked")
	}
	if p := MarkGuest(ctx, features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: 2}); p.Guest {
		t.Error("a guest of tenant 1 is marked a guest in tenant 2")
	}
}
