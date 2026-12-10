package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	workflowsnodes "github.com/SgtFlame/foundation/backend/features/workflows/nodes"
)

// Workflows (forge 50a-1): Expand parameters and Step catalog, the nodes
// the workflows library app's engine graphs use. The app itself is seeded
// by Forge's starter.
func init() {
	Register(Feature{
		Name: "workflows",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			workflowsnodes.Contribute(reg)
			return nil
		},
	})
}
