package wiring

import (
	"context"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/logging"
)

// Assignments (forge 49a-1): the Assignments library app seeded in every
// tenant; once seeded, standing assignments wake on record changes and
// connector events (forge 49f-1).
func init() {
	var env *Env
	Register(Feature{
		Name:       "assignments",
		Contribute: func(_ *extensions.Registry, e *Env) error { env = e; return nil },
		Seed: func(ctx context.Context, s Started) error {
			ids, err := s.Tenants()
			if err != nil {
				return err
			}
			for _, t := range ids {
				if t == foundation.GlobalTenantID {
					continue
				}
				// one tenant's failure leaves the others and the server running
				if err := assignments.SeedApp(foundation.BackgroundArgs(ctx), t, s.Store, s.Apps, s.Bus); err != nil {
					logging.In("assignments").Error(ctx, err, "cannot seed the Assignments app in tenant %d", t)
				}
			}
			p, ok := s.Store.(*project.Projections)
			if !ok {
				return nil
			}
			return assignments.StartWakes(ctx, func() assignments.WakeDeps {
				return assignments.WakeDeps{Projections: p, Data: env.RecordDeps(), Bus: s.Bus}
			}, s.Tenants, 0)
		},
	})
}
