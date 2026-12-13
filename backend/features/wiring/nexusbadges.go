package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/nexus/badges"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// A Nexus space's badges (forge 68j-2): the nexus.badges query.
func init() {
	Register(Feature{
		Name: "nexusbadges",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			badges.Contribute(reg, func() data.Deps { return env.RecordDeps() })
			return nil
		},
	})
}
