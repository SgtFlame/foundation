package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	plannermode "github.com/SgtFlame/foundation/backend/features/planner/mode"
	plannernodes "github.com/SgtFlame/foundation/backend/features/planner/nodes"
)

// Planner (forge 46b): Plan schedule, the deterministic scheduler the
// tasks and calendar apps' planning graphs call; and (forge 46e) the
// 🗓️ Planner chat mode.
func init() {
	Register(Feature{
		Name: "planner",
		Contribute: func(reg *extensions.Registry, _ *Env) error {
			plannernodes.Contribute(reg)
			plannermode.Contribute(reg)
			return nil
		},
	})
}
