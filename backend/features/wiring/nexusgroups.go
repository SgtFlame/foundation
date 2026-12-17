package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/nexus/groupspaces"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// The Nexus spaces that name a group (forge 88e): the nexus.groupSpaces
// query a group's Access tab shows.
func init() {
	Register(Feature{
		Name: "nexusgroups",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			groupspaces.Contribute(reg, func() data.Deps { return env.RecordDeps() })
			return nil
		},
	})
}
