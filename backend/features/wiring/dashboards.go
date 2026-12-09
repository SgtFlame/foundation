package wiring

import (
	"github.com/SgtFlame/foundation/backend/features/dashboards/chart"
	dashboardsnodes "github.com/SgtFlame/foundation/backend/features/dashboards/nodes"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	recordsdata "github.com/SgtFlame/foundation/backend/features/records/data"
)

// Dashboards (forge 48a-1): Read widget, the node the dashboards library
// app's widget query, its dashboards.query tool and scheduled reports read
// a widget with, and Render chart (forge 48b-1a), which draws one as a PNG
// for a report. The app itself is seeded by Forge's starter.
func init() {
	Register(Feature{
		Name: "dashboards",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			dashboardsnodes.Contribute(reg, func() recordsdata.Deps { return env.RecordDeps() })
			// Render chart (forge 48b-1a): PNGs drawn in a child of this program
			dashboardsnodes.ContributeRender(reg, func() chart.Renderer {
				if exe := env.Executable(); exe != "" {
					return chart.Child(exe)
				}
				return nil
			})
			return nil
		},
	})
}
