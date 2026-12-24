package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/forwards"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// A host's ports that go to its containers (forge 23g-2).
func init() {
	Register(Feature{
		Name: "forwards",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			forwards.Contribute(reg, env.Forwards)
			return nil
		},
	})
}

// Forwards is what the forwarded ports need.
func (e *Env) Forwards() forwards.Deps {
	d := forwards.Deps{Records: e.RecordDeps()}
	if e == nil {
		return d
	}
	if e.Infra != nil {
		d.Infra = *e.Infra
	}
	if e.Control != nil {
		d.Facts = forwards.ControlFacts(&ctl.Control{JS: e.Control})
	}
	return d
}
