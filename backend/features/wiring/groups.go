package wiring

import (
	"context"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/rest/authzhandlers"
	"github.com/SgtFlame/foundation/backend/features/authz/rest/grouphandlers"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	groupimpl "github.com/SgtFlame/foundation/backend/features/authz/services/groupservice/impl"
	groupproxy "github.com/SgtFlame/foundation/backend/features/authz/services/groupservice/proxy"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

var groupsEnv *Env

// Groups (forge 88c): their tables are authz's models, and serve registers
// their routes.
func init() {
	Register(Feature{
		Name: "groups",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			groupsEnv = env
			authzhandlers.ContributeLive(reg)
			grouphandlers.ContributeLive(reg, Groups, func(ctx context.Context) (<-chan struct{}, error) {
				nc := env.servicesConn()
				if nc == nil {
					return make(chan struct{}), nil
				}
				return GrantChanges(nc)(ctx)
			})
			return nil
		},
		Services: func(*Env) { Groups() },
	})
}

// Groups is the groups' service, once serve has made the application
// database and the policy.
func Groups() groupservice.Service {
	return groupproxy.Use(groupsEnv.Services(), func() groupservice.Service {
		return groupimpl.CreateService(func() groupimpl.Deps {
			gdb := groupsEnv.Identity.DB
			return groupimpl.Deps{Policy: authz.Installed(),
				Tenant: func(ctx context.Context, tenant uint64) (bool, error) {
					var n int64
					err := gdb.WithContext(ctx).Model(&identity.Tenant{}).Where("id = ?", tenant).Count(&n).Error
					return n > 0, err
				},
				Member: func(ctx context.Context, tenant, user uint64) (bool, error) {
					var n int64
					err := gdb.WithContext(ctx).Model(&identity.Membership{}).Where("tenant_id = ? AND user_id = ? AND kind = ?", tenant, user, identity.KindMember).Count(&n).Error
					return n > 0, err
				},
				// Who is in the Nexus spaces that name a group follows
				// the group (forge 88e); the hourly sweep catches what
				// this misses
				Changed: func(ctx context.Context, tenant uint64) {
					if groupsEnv.FireTrigger == nil {
						return
					}
					args := foundation.ServiceArgs{Ctx: context.WithoutCancel(ctx), Principal: foundation.ServicePrincipal(tenant)}
					if err := groupsEnv.FireTrigger(args, nexus.AppID, "onAudienceSweep"); err != nil {
						logging.In("authz").Error(ctx, err, "groups: cannot start the spaces' audience sweep")
					}
				},
			}
		})
	})
}
