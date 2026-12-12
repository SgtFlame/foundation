package authz

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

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
// not a guest (forge 68a-2): an audience of "members" holds them. In the
// global tenant, which has no members (forge 68e-1), it is every Axiom
// member: a person who is a member of some tenant, as SetMembersAnywhere
// answers, so a global space's members audience is every Axiom member.
func IsMember(p features.Principal) bool {
	if p.Kind != features.PrincipalUser || p.UserID == 0 {
		return false
	}
	if p.TenantID == features.GlobalTenantID {
		f := anywhere.Load()
		return f != nil && (*f)(context.Background(), p.UserID)
	}
	return !p.Guest
}

// MemberAnywhere tells whether a user is a member (not a guest) of any
// tenant.
type MemberAnywhere func(ctx context.Context, user uint64) bool

var anywhere atomic.Pointer[MemberAnywhere]

// SetMembersAnywhere sets who answers whether a user is a member of some
// tenant (identity, wired by serve; forge 68e-1); nil forgets it, and
// nobody is then a member in the global tenant.
func SetMembersAnywhere(f MemberAnywhere) {
	if f == nil {
		anywhere.Store(nil)
		return
	}
	anywhere.Store(&f)
}
