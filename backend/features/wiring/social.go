package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/social"
	"github.com/SgtFlame/foundation/backend/features/social/socialtest"
)

// Social publishing (forge 62h-2a): social.publishing@1, the contract for
// social networks a business publishes to, and the Social test server with
// its control call. Bluesky and Mastodon follow in 62h-2b.
func init() {
	Register(Feature{
		Name: "social",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			social.Contribute(reg)
			socialtest.Contribute(reg)
			socialtest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // socialtest.call, for forge socialtest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, socialtest.Type())
			o.Contracts = append(o.Contracts, social.Contract(), socialtest.ControlContract())
			o.Impls = append(o.Impls, socialtest.Default.Impl())
		},
	})
}
