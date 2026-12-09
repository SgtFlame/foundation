package wiring

import (
	"context"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	gtmmode "github.com/SgtFlame/foundation/backend/features/gtm/mode"
	gtmprefs "github.com/SgtFlame/foundation/backend/features/gtm/prefs"
	"github.com/gin-gonic/gin"
)

// Go to market (forge 62a-3): the 🧭 GTM strategist chat mode; the
// preference centre at /prefs/<token> and its Preferences link node
// (forge 62b-2), at the forms' public address. The gtm library app itself
// is seeded by Forge's starter after crm.
func init() {
	Register(Feature{
		Name: "gtm",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			gtmmode.Contribute(reg)
			gtmprefs.Contribute(reg, func(ctx context.Context, tenant uint64) string { return formsBase(ctx, env, tenant) }, func() gtmprefs.JetStreamFor {
				if env == nil {
					return nil
				}
				return env.JetStreamFor
			})
			return nil
		},
		Routes: func(router gin.IRouter, env *Env) {
			gtmprefs.Register(router, func() gtmprefs.Deps {
				return gtmprefs.Deps{Records: env.RecordDeps(), JetStream: env.JetStreamFor}
			})
		},
	})
}
