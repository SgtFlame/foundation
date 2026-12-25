package wiring

import (
	"context"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/ops"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/logging"
)

// The operation log (forge 099-060) goes on in every tenant that has one
// from the server's start, rather than from when somebody next reads it.
func init() {
	Register(Feature{
		Name:       "opslog",
		Contribute: func(*extensions.Registry, *Env) error { return nil },
		SeedTenant: func(ctx context.Context, s Started, t uint64) error { return ops.Resume(ctx, s.Store, t) },
		// SeedTenant leaves out the global tenant. The log is not worth
		// stopping the server for.
		Seed: func(ctx context.Context, s Started) error {
			if err := ops.Resume(ctx, s.Store, foundation.GlobalTenantID); err != nil {
				logging.In("opslog").Error(ctx, err, "cannot resume the global tenant's operation log")
			}
			return nil
		},
	})
}
