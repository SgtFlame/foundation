package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/forms"
	formspublic "github.com/SgtFlame/foundation/backend/features/forms/public"
	recordsdata "github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/gin-gonic/gin"
)

// Forms (forge 45a): the form resource type and form.publish,
// form.unpublish, form.rotateToken and form.submit, the
// forms.definition and forms.submissions queries; the public pages at /f/<token> (forge 45b); the forms library app's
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
		// The public form pages (forge 45b) at /f/<token>
		Routes: func(router gin.IRouter, env *Env) {
			formspublic.Register(router, func() formspublic.Deps {
				return formspublic.Deps{Records: env.RecordDeps(), JetStream: env.JetStreamFor}
			})
		},
	})
}
