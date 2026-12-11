package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/payments"
	"github.com/SgtFlame/foundation/backend/features/payments/stripe"
	"github.com/SgtFlame/foundation/backend/features/payments/stripetest"
)

// Payments (forge 55b): payments.stripe@1, Stripe (stripe.api) on its
// REST API, and the Stripe test server with its control call.
func init() {
	Register(Feature{
		Name: "payments",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			payments.Contribute(reg)
			connectors.ContributeBuiltins(reg, "payments", nil, []connectors.Type{stripe.Type()})
			stripetest.Contribute(reg)
			stripetest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // stripetest.call, for forge stripetest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, stripetest.Type(), stripe.Type())
			o.Contracts = append(o.Contracts, payments.Contract(), stripetest.ControlContract())
			o.Impls = append(o.Impls, stripetest.Default.Impl(), stripe.Impl(stripe.Options{}))
		},
	})
}
