package wiring

import (
	"context"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/project"
)

// Assignments (forge 49a-1): the Assignments library app seeded in every
// tenant; once seeded, standing assignments wake on record changes and
// connector events (forge 49f-1).
func init() {
	var env *Env
	Register(Feature{
		Name:       "assignments",
		Contribute: func(_ *extensions.Registry, e *Env) error { env = e; return nil },
		SeedTenant: func(ctx context.Context, s Started, t uint64) error {
			return assignments.SeedApp(foundation.BackgroundArgs(ctx), t, s.Store, s.Apps, s.Bus)
		},
		Seed: func(ctx context.Context, s Started) error {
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
