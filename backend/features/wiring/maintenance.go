package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/maintenance"
)

// Maintenance notices (forge 23d-7b): the maintenance.notice query. The
// control plane's follower keeps what a host's axiomd announces.
func init() {
	Register(Feature{
		Name: "maintenance",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			maintenance.Contribute(reg, pushJetStream(env))
			return nil
		},
	})
}
