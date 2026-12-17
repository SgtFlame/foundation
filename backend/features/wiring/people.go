package wiring

import (
	"context"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/people"
)

// People (forge 26l-2a): the People library app seeded in every tenant.
func init() {
	Register(Feature{
		Name:       "people",
		Contribute: func(*extensions.Registry, *Env) error { return nil },
		SeedTenant: func(ctx context.Context, s Started, t uint64) error {
			return people.SeedApp(foundation.BackgroundArgs(ctx), t, s.Store, s.Apps, s.Bus)
		},
	})
}
