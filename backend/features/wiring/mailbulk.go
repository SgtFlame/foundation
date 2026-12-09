package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/mailbulk"
	"github.com/SgtFlame/foundation/backend/features/mailbulk/bulktest"
)

// Bulk email (forge 62c-1a): mail.bulk@1, the contract for bulk email
// providers, and the Bulk mail test server with its control call.
func init() {
	Register(Feature{
		Name: "mailbulk",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			mailbulk.Contribute(reg)
			bulktest.Contribute(reg)
			bulktest.ContributeLive(reg, func() connections.Deps { return env.Connections() }) // bulktest.call, for forge bulktest
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, bulktest.Type())
			o.Contracts = append(o.Contracts, mailbulk.Contract(), bulktest.ControlContract())
			o.Impls = append(o.Impls, bulktest.Default.Impl())
		},
	})
}
