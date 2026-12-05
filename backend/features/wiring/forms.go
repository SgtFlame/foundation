package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/forms"
	recordsdata "github.com/SgtFlame/foundation/backend/features/records/data"
)

// Forms (forge 45a): the form resource type and form.publish,
// form.unpublish, form.rotateToken and form.submit, the
// forms.definition and forms.submissions queries; the forms library app's
// definitions are features/forms/app, seeded by Forge's starter.
func init() {
	Register(Feature{
		Name: "forms",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			forms.ContributeAccess(reg)
			forms.Contribute(reg, func() recordsdata.Deps { return env.RecordDeps() })
			forms.ContributeQueries(reg, func() recordsdata.Deps { return env.RecordDeps() })
			return nil
		},
	})
}
