package wiring

import (
	"strings"

	feat "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/guides"
)

// Guides (forge 170k-2): guides as definitions on the def stream, their
// ops, guide.list, guide.describe and guide.check; an until may name an
// installed app's command (<appId>.<name>).
func init() {
	Register(Feature{
		Name: "guides",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			guides.ContributeAccess(reg)
			guides.Contribute(reg, func() guides.Deps {
				if env == nil || env.Records == nil {
					return guides.Deps{}
				}
				store := env.RecordDeps().Projections
				return guides.Deps{
					Store: store,
					Command: func(args feat.ServiceArgs, name string) bool {
						app, cmd, ok := strings.Cut(name, ".")
						if !ok {
							return false
						}
						in, ok := installs.Running(args.Context(), store, args.Principal.TenantID, app)
						if !ok {
							return false
						}
						for _, c := range in.Version.Manifest.Commands {
							if c.Type == cmd {
								return true
							}
						}
						return false
					},
				}
			})
			return nil
		},
	})
}
