package authz

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
)

// TenantRoles gives the ids, as text, of the roles a person holds on their
// tenant itself (forge 68a-2): built-in, custom and contributed tenant
// roles granted on tenant:<id>, so an app can give something to everyone
// holding a role (a Nexus space moderated by everyone with Support) and
// check it at each request. A guest holds none for this purpose, and so
// does anyone who is not a user.
func TenantRoles(ctx context.Context, p features.Principal) []string {
	pol := installed.Load()
	if pol == nil || p.Kind != features.PrincipalUser || p.Guest || p.UserID == 0 {
		return nil
	}
	grants, err := pol.GrantsOf(p.UserID)
	if err != nil {
		return nil
	}
	tenant := Resource("tenant", p.TenantID)
	var out []string
	for _, g := range grants {
		path := Split(g.Resource)
		if len(path) == 1 && path[0] == tenant {
			out = append(out, strconv.FormatUint(g.RoleID, 10))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// HoldsRole tells whether p holds the tenant role with this id on their
// tenant (forge 68a-2); the id may carry a "role:" prefix, as a Nexus
// audience names it.
func HoldsRole(ctx context.Context, p features.Principal, role string) bool {
	role = strings.TrimPrefix(strings.TrimSpace(role), "role:")
	return role != "" && slices.Contains(TenantRoles(ctx, p), role)
}

// IsMember tells whether p is a person who is a member of their tenant,
// not a guest (forge 68a-2): an audience of "members" holds them.
func IsMember(p features.Principal) bool {
	return p.Kind == features.PrincipalUser && !p.Guest && p.UserID != 0
}
