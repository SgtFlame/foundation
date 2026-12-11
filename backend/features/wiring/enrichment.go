package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/enrichment"
	"github.com/SgtFlame/foundation/backend/features/enrichment/enrichtest"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// Enrichment (forge 62k-1): crm.enrichment@1, the contract for data
// providers that fill in people and companies, the Enrichment test server
// with its control call, and the Verify email node (syntax, throwaway
// domains, MX, through the system's resolver).
func init() {
	Register(Feature{
		Name: "enrichment",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			enrichment.Contribute(reg)
			enrichtest.Contribute(reg)
			enrichment.ContributeVerify(reg, nil)                                                // the system's resolver
			enrichtest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // enrichtest.call, for forge enrichtest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, enrichtest.Type())
			o.Contracts = append(o.Contracts, enrichment.Contract(), enrichtest.ControlContract())
			o.Impls = append(o.Impls, enrichtest.Default.Impl())
		},
	})
}
