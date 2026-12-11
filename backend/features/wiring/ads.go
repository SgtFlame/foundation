package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/ads/adstest"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// Ad reporting (forge 62j-6): ads.reporting@1, the read-only contract for
// ad networks' spend, and the Ads test server with its control call;
// Google Ads, Meta and LinkedIn Ads in 62j-7.
func init() {
	Register(Feature{
		Name: "ads",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			ads.Contribute(reg)
			adstest.Contribute(reg)
			adstest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // adstest.call, for forge adstest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, adstest.Type())
			o.Contracts = append(o.Contracts, ads.Contract(), adstest.ControlContract())
			o.Impls = append(o.Impls, adstest.Default.Impl())
		},
	})
}
