package wiring

import (
	"context"

	feat "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	gtmbook "github.com/SgtFlame/foundation/backend/features/gtm/book"
	gtmlanding "github.com/SgtFlame/foundation/backend/features/gtm/landing"
	gtmmode "github.com/SgtFlame/foundation/backend/features/gtm/mode"
	gtmprefs "github.com/SgtFlame/foundation/backend/features/gtm/prefs"
	"github.com/SgtFlame/foundation/backend/features/tools"
	"github.com/gin-gonic/gin"
)

// Go to market (forge 62a-3): the 🧭 GTM strategist chat mode; the
// preference centre at /prefs/<token> and its Preferences link node
// (forge 62b-2), at the forms' public address. The gtm library app itself
// is seeded by Forge's starter after crm. The public booking pages at
// /book/<token> and their Booking link node (forge 62g-2). Landing pages
// at /p/<tenant>/<slug> and the Render landing page node (forge 62f-1).
func init() {
	var registry *extensions.Registry
	Register(Feature{
		Name: "gtm",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			gtmmode.Contribute(reg)
			if env != nil {
				registry = reg // the serving registry, not a catalog's
			}
			jsFor := func() gtmprefs.JetStreamFor {
				if env == nil {
					return nil
				}
				return env.JetStreamFor
			}
			gtmbook.Contribute(reg, func(ctx context.Context, tenant uint64) string { return formsBase(ctx, env, tenant) }, jsFor)
			gtmlanding.Contribute(reg, func(ctx context.Context, tenant uint64) string { return formsBase(ctx, env, tenant) })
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
			gtmlanding.Register(router, func() gtmlanding.Deps {
				return gtmlanding.Deps{
					Records:   env.RecordDeps(),
					JetStream: env.JetStreamFor,
					Base:      func(ctx context.Context, tenant uint64) string { return formsBase(ctx, env, tenant) },
				}
			})
			gtmbook.Register(router, func() gtmbook.Deps {
				return gtmbook.Deps{
					Records:   env.RecordDeps(),
					JetStream: env.JetStreamFor,
					Tools: func(args feat.ServiceArgs) []tools.Tool {
						if registry == nil {
							return nil
						}
						return tools.Available(registry, args)
					},
					Base: func(ctx context.Context, tenant uint64) string { return formsBase(ctx, env, tenant) },
				}
			})
		},
	})
}
