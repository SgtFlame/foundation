package authz

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/SgtFlame/foundation/backend/features"
)

// A Deriver gives the roles p holds on one resource of a type because of
// what the resource itself says (forge 68x-1: a Nexus space's members and
// audiences), without a grant having been written, as a group gives its
// roles. It is asked at each check the grants do not allow, so it must be
// cheap and must not Check the same resource. resource is the path after
// the tenant's segment, ending in the type's own ("app:nexus", "space:42").
type Deriver func(ctx context.Context, p features.Principal, resource []string) []Role

var (
	deriveMu sync.RWMutex
	derivers = map[string]Deriver{} // resource type → who answers
)

// DeriveRoles sets who answers which roles a principal holds on a
// resource of the type, replacing what answered before (a server set up
// again in one process, as tests do); nil removes it.
func DeriveRoles(resourceType string, d Deriver) {
	deriveMu.Lock()
	defer deriveMu.Unlock()
	if d == nil {
		delete(derivers, resourceType)
		return
	}
	derivers[resourceType] = d
}

// derived is the roles p holds on the resource at path through its type's
// Deriver: a user's or an agent's, in its own tenant.
func derived(ctx context.Context, p features.Principal, typ ResourceType, path []string) []Role {
	if p.Kind != features.PrincipalUser && p.Kind != features.PrincipalAgent {
		return nil
	}
	if len(path) < 2 || path[0] != Resource("tenant", p.TenantID) || !strings.HasPrefix(path[len(path)-1], typ.ID+":") {
		return nil
	}
	deriveMu.RLock()
	d := derivers[typ.ID]
	deriveMu.RUnlock()
	if d == nil {
		return nil
	}
	return d(ctx, p, path[1:])
}

// ResourceOf is the path of one resource of a type in the principal's
// tenant: tenant:1/space:42, or below the app the type says it lives
// under (ResourceType.Under), tenant:1/app:nexus/space:42.
func ResourceOf(p features.Principal, typ ResourceType, id string) string {
	path := Tenant(p) + "/"
	if typ.Under != "" {
		path += typ.Under + "/"
	}
	return path + typ.ID + ":" + id
}

// May tells whether p holds action on the resource with this id, whose
// type says where it lives: a row rule's principal.may('space.invite',
// record.space) (forge 68x-1). It audits nothing.
func May(ctx context.Context, p features.Principal, action, id string) bool {
	pol := installed.Load()
	if pol == nil || id == "" {
		return false
	}
	typ, _, ok := actionOf(pol.registry, action)
	if !ok {
		return false
	}
	return pol.Explain(ctx, p, action, ResourceOf(p, typ, id)).Allowed
}

// HeldWith is every action of the type p holds on the resource, by name:
// through the grants, and through roles the caller has already found p to
// hold there (a command that read the membership itself, so it decides on
// what it read). With no policy installed only those roles count.
func HeldWith(ctx context.Context, p features.Principal, typ ResourceType, resource string, roles []Role) map[string]bool {
	path := Split(resource)
	pol := installed.Load()
	held := make(map[string]bool, len(typ.Actions))
	for _, a := range typ.Actions {
		action := Permission(typ.ID, a.Name)
		has := slices.ContainsFunc(roles, func(r Role) bool { return r.HoldsOn(action, path) })
		if !has && pol != nil && p.Kind != features.PrincipalAnonymous && p.Kind != features.PrincipalSubmitter && p.Kind != features.PrincipalService {
			if found, why := pol.allowing(ctx, p, typ, action, path, true); why == "" {
				has = len(found) > 0
			}
		}
		held[a.Name] = has
	}
	return held
}
