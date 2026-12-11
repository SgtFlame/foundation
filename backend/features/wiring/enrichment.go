package wiring

import (
	"context"
	"net"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/enrichment"
	"github.com/SgtFlame/foundation/backend/features/enrichment/enrichtest"
	"github.com/SgtFlame/foundation/backend/features/enrichment/hunter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// enrichmentEnv is the env the enrichment feature was contributed with,
// read by its provider types when they count a lookup.
var enrichmentEnv *Env

// Enrichment (forge 62k-1): crm.enrichment@1, the contract for data
// providers that fill in people and companies, the Enrichment test server
// with its control call, and the Verify email node (syntax, throwaway
// domains, MX, through the system's resolver); Hunter.io (forge 62k-2),
// its lookups counted in Usage as feature "enrich".
func init() {
	Register(Feature{
		Name: "enrichment",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			enrichmentEnv = env
			enrichment.Contribute(reg)
			enrichtest.Contribute(reg)
			enrichment.ContributeVerify(reg, func() enrichment.MXResolver { return enrichtest.Resolver(net.DefaultResolver) }) // the system's resolver; the test server's .test domains take mail (forge 62k-4)
			enrichtest.ContributeLive(reg, func() connections.Deps { return env.Connections() })                               // enrichtest.call, for forge enrichtest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, enrichtest.Type(), hunter.Type())
			o.Contracts = append(o.Contracts, enrichment.Contract(), enrichtest.ControlContract())
			o.Impls = append(o.Impls, enrichtest.Default.Impl(), hunter.Impl(hunter.Options{Meter: enrichmentMeter}))
		},
	})
}

// enrichmentMeter writes a usage record of feature "enrich" per lookup.
func enrichmentMeter() enrichment.Meter {
	r := enrichmentEnv.Recorder()
	if r == nil {
		return nil
	}
	return func(ctx context.Context, provider, op string, status int, start time.Time) {
		r.Lookup(ctx, "enrich", provider, op, status, start)
	}
}
