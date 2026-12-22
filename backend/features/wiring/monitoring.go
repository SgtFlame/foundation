package wiring

import (
	"context"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/monitoring/natsmon"
)

// Monitoring (forge 72b-1): the monitoring.nats query. serve starts the
// reading itself, with the control plane's connections.
func init() {
	Register(Feature{
		Name: "monitoring",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			natsmon.Contribute(reg, func() natsmon.QueryDeps {
				if env == nil {
					return natsmon.QueryDeps{}
				}
				return natsmon.QueryDeps{Control: env.Control, Tenants: func(ctx context.Context) (map[uint64]string, error) {
					if env.Identity == nil {
						return nil, nil
					}
					var ts []identity.Tenant
					if err := env.Identity.DB.WithContext(ctx).Find(&ts).Error; err != nil {
						return nil, err
					}
					out := map[uint64]string{}
					for _, t := range ts {
						out[t.ID] = t.Name
					}
					return out, nil
				}}
			})
			return nil
		},
	})
}
