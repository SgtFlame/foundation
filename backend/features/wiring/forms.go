package wiring

import (
	"context"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/forms"
	formspublic "github.com/SgtFlame/foundation/backend/features/forms/public"
	recordsdata "github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/gin-gonic/gin"
)

// Forms (forge 45a): the form resource type and form.publish,
// form.unpublish, form.rotateToken and form.submit, the
// forms.definition, forms.submissions and forms.fill (the Form view, 45c) queries; the public pages at /f/<token> (forge 45b) with the tenant's forms section (branding, Turnstile; 45b-2b); the forms library app's
// definitions are features/forms/app, seeded by Forge's starter.
func init() {
	Register(Feature{
		Name: "forms",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			forms.ContributeAccess(reg)
			formspublic.ContributeSettings(reg)
			forms.Contribute(reg, func() recordsdata.Deps { return env.RecordDeps() })
			forms.ContributeQueries(reg, func() recordsdata.Deps { return env.RecordDeps() })
			forms.ContributeFill(reg, func() recordsdata.Deps { return env.RecordDeps() })
			return nil
		},
		// The public form pages (forge 45b) at /f/<token>
		Routes: func(router gin.IRouter, env *Env) {
			formspublic.Register(router, func() formspublic.Deps {
				return formspublic.Deps{Records: env.RecordDeps(), JetStream: env.JetStreamFor, Settings: func(ctx context.Context, tenant uint64) formspublic.Settings {
					if env.Config == nil {
						return formspublic.Settings{}
					}
					// as the tenant's service, so a tenant's settings are read and nobody's own
					st, _ := config.Read[formspublic.Settings](env.Config, foundation.ServiceArgs{Ctx: ctx, Principal: foundation.ServicePrincipal(tenant)}, formspublic.SectionID)
					return st
				}}
			})
		},
	})
}
