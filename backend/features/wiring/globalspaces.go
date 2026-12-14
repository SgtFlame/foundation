package wiring

import (
	"context"
	"strings"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice"
	"github.com/SgtFlame/foundation/backend/features/live/services/liveservice"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	nexusglobal "github.com/SgtFlame/foundation/backend/features/nexus/global"
)

// Global spaces (forge 68e-1): the global tenant made a hosting tenant
// with the Nexus app and no members, the Global spaces administrator role
// (pinned to it) whose holders act there from their own tenant's live
// connection, members reaching it as its guests, and nexus.global.join, by
// which a member opens a global space open to every Axiom member.
func init() {
	var started *Env
	Register(Feature{
		Name: "globalspaces",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			authz.ContributedRoles.Register(reg, authz.ContributedRole{Descriptor: extensions.Descriptor{ID: "nexus.globalAdmin", Source: "nexus", Order: int(authz.RoleGlobalSpacesAdmin)}, Role: authz.GlobalSpacesAdmin()})
			nexusglobal.Contribute(reg, func() nexusglobal.Deps { return globalDeps(env) })
			if env != nil {
				started = env
				liveservice.SetGlobal(nexusglobal.Reach{Guest: func(ctx context.Context, tenant, user uint64) bool {
					return env.Identity != nil && identity.IsGuest(ctx, env.Identity.DB, tenant, user)
				}})
			}
			return nil
		},
		// The global tenant's row and its Nexus app, once, in every process
		Seed: func(ctx context.Context, s Started) error {
			env := started
			if env == nil || env.Identity == nil {
				return nil
			}
			name := strings.TrimSpace(guestSettings(ctx, env).Brand.Name)
			if _, err := identity.EnsureGlobalTenant(ctx, env.Identity.DB, name); err != nil {
				logging.In("nexus").Error(ctx, err, "cannot make the global tenant")
				return nil
			}
			args := foundation.BackgroundArgs(ctx)
			args.Principal = foundation.ServicePrincipal(foundation.GlobalTenantID)
			if err := nexus.Seed(args, s.Store, s.Apps, s.Bus); err != nil {
				logging.In("nexus").Error(ctx, err, "cannot seed the Nexus app in the global tenant")
			}
			return nil
		},
	})
}

func globalDeps(env *Env) nexusglobal.Deps {
	if env == nil || env.Identity == nil {
		return nexusglobal.Deps{}
	}
	id := env.Identity
	return nexusglobal.Deps{
		Records: env.RecordDeps(),
		AddGuest: func(a tenantservice.AddGuestArgs) tenantservice.AddGuestResponse {
			t := tenants(env)
			if t == nil {
				return tenantservice.AddGuestResponse{Common: *a.Fail(503, logging.In("nexus").Code("unavailable").Public("try again in a minute").New("no tenant service"))}
			}
			return t.AddGuest(a)
		},
		User: func(ctx context.Context, user uint64) (string, string) { return identity.UserEmail(ctx, id.DB, user) },
		LeaveTenant: func(ctx context.Context, tenant, user uint64) (bool, error) {
			return leaveTenant(ctx, env, tenant, user)
		},
	}
}
