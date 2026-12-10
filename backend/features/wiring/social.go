package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/social"
	"github.com/SgtFlame/foundation/backend/features/social/ayrshare"
	"github.com/SgtFlame/foundation/backend/features/social/bluesky"
	"github.com/SgtFlame/foundation/backend/features/social/linkedin"
	"github.com/SgtFlame/foundation/backend/features/social/mastodon"
	"github.com/SgtFlame/foundation/backend/features/social/meta"
	socialnodes "github.com/SgtFlame/foundation/backend/features/social/nodes"
	"github.com/SgtFlame/foundation/backend/features/social/socialtest"
	"github.com/SgtFlame/foundation/backend/features/social/x"
)

// Social publishing (forge 62h-2a): social.publishing@1, the contract for
// social networks a business publishes to, and the Social test server with
// its control call; Bluesky (app password) and Mastodon (access token)
// in 62h-2b; Facebook Pages and Instagram (social.meta, Facebook Login)
// in 66d-2; LinkedIn through Ayrshare (social.ayrshare) in 66d-2b; a
// person's own LinkedIn profile (social.linkedin) and X (social.x) in
// 62h-3a and 62h-3b.
func init() {
	Register(Feature{
		Name: "social",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			social.Contribute(reg)
			connectors.ContributeBuiltins(reg, "social", nil, []connectors.Type{bluesky.Type(), mastodon.Type(), meta.Type(), ayrshare.Type(), linkedin.Type(), x.Type()})
			socialtest.Contribute(reg)
			socialnodes.Contribute(reg, func() string { return env.Knowledge().Root })           // Images for a post (62h-2c)
			socialtest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // socialtest.call, for forge socialtest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, socialtest.Type(), bluesky.Type(), mastodon.Type(), meta.Type(), ayrshare.Type(), linkedin.Type(), x.Type())
			o.Contracts = append(o.Contracts, social.Contract(), socialtest.ControlContract())
			o.Impls = append(o.Impls, socialtest.Default.Impl(), bluesky.Impl(bluesky.Options{}), mastodon.Impl(mastodon.Options{}), meta.Impl(meta.Options{}), ayrshare.Impl(ayrshare.Options{}), linkedin.Impl(linkedin.Options{}), x.Impl(x.Options{}))
		},
	})
}
