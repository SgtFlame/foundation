package wiring

import (
	"context"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/timetrack"
)

// Time tracking (forge 47c-1): the Time tracking library app seeded in every tenant.
func init() {
	Register(Feature{
		Name:       "timetrack",
		Contribute: func(*extensions.Registry, *Env) error { return nil },
		SeedTenant: func(ctx context.Context, s Started, t uint64) error {
			return timetrack.SeedApp(foundation.BackgroundArgs(ctx), t, s.Store, s.Apps, s.Bus)
		},
	})
}
