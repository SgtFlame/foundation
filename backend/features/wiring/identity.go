package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	identitynodes "github.com/SgtFlame/foundation/backend/features/identity/nodes"
	"github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice"
	tenantimpl "github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice/impl"
	tenantproxy "github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice/proxy"
)

// Identity (forge 66c-1): the Add guest node, over the tenant service the
// locator gives (serve makes it with the application database first).
func init() {
	Register(Feature{
		Name: "identity",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			identitynodes.Contribute(reg, func() tenantservice.Service {
				loc := env.Services()
				if loc == nil {
					return nil
				}
				return tenantproxy.Use(loc, func() tenantservice.Service { return tenantimpl.CreateService() })
			})
			return nil
		},
	})
}
