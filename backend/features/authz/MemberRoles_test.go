package authz

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// An app role with Members is held by every member of its tenant without a
// grant (forge 26l-2a), past the app's fence, and by its agents (forge
// 26l-2c), but not in another tenant or by a guest unless it also takes
// guests.
func TestMemberRoles(t *testing.T) {
	ctx := context.Background()
	pol := testPolicy(t)
	ResourceTypes.Register(pol.registry, ResourceType{
		Descriptor: extensions.Descriptor{ID: "record"}, Parent: "tenant", Fence: "app",
		Actions: []Action{{Name: "read", Class: ClassRead}, {Name: "update", Class: ClassWrite}},
	})
	Install(pol)
	t.Cleanup(func() { Install(nil) })
	if _, err := pol.SyncAppRoles(ctx, 1, "people", []AppRole{
		{ID: "member", Name: "Member", Members: true, Permissions: []string{"app:people/entity:peopleProfile/record.read"}},
		{ID: "admin", Name: "Admin", Permissions: []string{"app:people/entity:peopleProfile/record.update"}},
	}); err != nil {
		t.Fatal(err)
	}
	profile := "tenant:1/app:people/entity:peopleProfile/record:7"
	user := func(id, tenant uint64, guest bool) features.Principal {
		return features.Principal{Kind: features.PrincipalUser, UserID: id, TenantID: tenant, Guest: guest}
	}
	if d := pol.Decide(ctx, user(3, 1, false), "record.read", profile); !d.Allowed {
		t.Errorf("a member may not read a profile: %s", d.Reason)
	}
	if d := pol.Decide(ctx, user(3, 1, false), "record.update", profile); d.Allowed {
		t.Error("a member holds a role nobody granted them")
	}
	if d := pol.Decide(ctx, user(3, 2, false), "record.read", "tenant:2/app:people/entity:peopleProfile/record:7"); d.Allowed {
		t.Error("a member of another tenant holds tenant 1's member role there")
	}
	if d := pol.Decide(ctx, user(4, 1, true), "record.read", profile); d.Allowed {
		t.Error("a guest holds a member role that takes no guests")
	}
	if _, err := pol.SyncAppRoles(ctx, 1, "people", []AppRole{
		{ID: "member", Name: "Member", Members: true, Guests: true, Permissions: []string{"app:people/entity:peopleProfile/record.read"}},
	}); err != nil {
		t.Fatal(err)
	}
	pol.Changed()
	if d := pol.Decide(ctx, user(4, 1, true), "record.read", profile); !d.Allowed {
		t.Errorf("a guest may not read with a member role that takes guests: %s", d.Reason)
	}
	// An agent of the tenant holds it as a member does
	roles, err := pol.Roles()
	if err != nil {
		t.Fatal(err)
	}
	grants, err := pol.grantsFor(features.AgentPrincipal(1, 77, 3), roles)
	if err != nil || len(grants) != 1 || grants[0].Resource != "tenant:1" {
		t.Errorf("an agent's grants: %v %v", grants, err)
	}
}
