package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// Infrastructure scripts (forge 23e-4b): the infra.shellcheck query, a
// script record's shellcheck findings for the script editor.
func init() {
	Register(Feature{
		Name: "infrascripts",
		Contribute: func(reg *extensions.Registry, _ *Env) error {
			controlplane.ContributeShellcheck(reg)
			return nil
		},
	})
}
