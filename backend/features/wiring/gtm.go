package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	gtmmode "github.com/SgtFlame/foundation/backend/features/gtm/mode"
)

// Go to market (forge 62a-3): the 🧭 GTM strategist chat mode. The gtm
// library app itself is seeded by Forge's starter after crm.
func init() {
	Register(Feature{
		Name: "gtm",
		Contribute: func(reg *extensions.Registry, _ *Env) error {
			gtmmode.Contribute(reg)
			return nil
		},
	})
}
