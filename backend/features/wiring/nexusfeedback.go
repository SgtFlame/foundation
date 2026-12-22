package wiring

import (
	"context"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/live/services/liveservice"
	"github.com/SgtFlame/foundation/backend/features/nexus/feedback"
)

// Posts that become tasks (forge 68n-1): the members' nexus.feedback.*
// calls, and the follower that keeps a post's status in step with its task,
// also when the post is in a global space.
func init() {
	var env *Env
	deps := func() feedback.Deps {
		return feedback.Deps{Records: env.RecordDeps(), Member: liveservice.MemberArgs}
	}
	Register(Feature{
		Name: "nexusfeedback",
		Contribute: func(reg *extensions.Registry, e *Env) error {
			env = e
			feedback.Contribute(reg, deps)
			return nil
		},
		Seed: func(ctx context.Context, s Started) error {
			p, ok := s.Store.(*project.Projections)
			if !ok || env == nil {
				return nil
			}
			started := env
			go func() {
				if started.Work.Wait(ctx) { // a restored server's old changes (forge 23d-7d)
					feedback.Start(ctx, p, deps, s.Tenants, 0)
				}
			}()
			return nil
		},
	})
}
