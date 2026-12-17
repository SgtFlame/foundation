package wiring

import (
	"context"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/tasks"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/asana"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/jira"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/linear"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/trackerfake"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/trello"
)

// Tasks (forge 30g): the tasks.tracker@1 contract and the Tasks test server
// with its control call; the Tasks library app seeded in every tenant
// (forge 30c).
func init() {
	Register(Feature{
		Name: "tasks",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			tracker.Contribute(reg)
			trackerfake.Contribute(reg, func() trackerfake.Dispatcher {
				if d := env.Connectors().Dispatcher; d != nil {
					return d
				}
				return nil
			})
			return nil
		},
		Adapter: func(o *adapter.Options) {
			o.Types = append(o.Types, trackerfake.Type(), asana.Type(), jira.Type(), linear.Type(), trello.Type())
			o.Contracts = append(o.Contracts, tracker.Contract(), trackerfake.ControlContract())
			o.Impls = append(o.Impls, trackerfake.Default.Impl(), asana.Impl(asana.Options{}), jira.Impl(jira.Options{}), linear.Impl(linear.Options{}), trello.Impl(trello.Options{}))
		},
		SeedTenant: func(ctx context.Context, s Started, t uint64) error {
			return tasks.SeedApp(foundation.BackgroundArgs(ctx), t, s.Store, s.Apps, s.Bus)
		},
	})
}
