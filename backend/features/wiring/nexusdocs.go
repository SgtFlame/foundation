package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/nexus/spacedocs"
)

// Space and channel documents (forge 68r-1): the nexusDoc collaboration
// room, whose saves are the Nexus app's saveDoc commands.
func init() {
	Register(Feature{
		Name: "nexusdocs",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			spacedocs.Contribute(reg, func() spacedocs.Deps { return spacedocs.Deps{Records: env.RecordDeps()} })
			return nil
		},
	})
}
