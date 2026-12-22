package installs

import (
	"context"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live"
)

// Superseded app projector generations are dropped (forge 26d-1's
// leftover). Each generation a process resolves is written down under the
// family app.<appId> (project.Projections.NoteResolved); after each install
// event the apps.projectors follower drops every one the install no longer
// runs, its bucket and consumer, all of them once uninstalled
// (DropResolved). Dropping is idempotent, so retries and every process are
// safe.

// GenerationsFollower drops superseded app projector generations.
const GenerationsFollower = "apps.projectors"

// generations is what dropping needs of the projections
// (project.Projections).
type generations interface {
	NoteResolved(ctx context.Context, tenant uint64, family, id string)
	DropResolved(ctx context.Context, tenant uint64, area live.Area, family string, keep map[string]bool) error
}

func family(app string) string { return "app." + app }

// noteGeneration writes down a generation a process resolved.
func noteGeneration(ctx context.Context, d Deps, tenant uint64, app, id string) {
	if g, ok := d.Projections.(generations); ok {
		g.NoteResolved(ctx, tenant, family(app), id)
	}
}

// dropSuperseded drops an app's written generations its install no longer
// runs: all of them once it is uninstalled.
func dropSuperseded(ctx context.Context, d Deps, tenant uint64, app string) error {
	g, ok := d.Projections.(generations)
	if !ok {
		return nil
	}
	keep := map[string]bool{}
	if in, ok := Running(ctx, d.Projections, tenant, app); ok {
		for _, p := range in.Version.Manifest.Projectors {
			if _, graph, ok := in.Version.Projector(p.Name); ok {
				keep[family(app)+"."+p.Name+"."+p.Generation(graph)] = true
			}
		}
	}
	return g.DropResolved(ctx, tenant, live.AreaRecords, family(app), keep)
}

// followGenerations runs dropSuperseded after each install event.
func followGenerations(args features.ServiceArgs, deps Deps) error {
	if _, ok := deps.Projections.(generations); !ok {
		return nil
	}
	tenant := args.Principal.TenantID
	t := live.Target{Area: live.AreaDefinitions, Type: TargetType, ID: "*"}
	return deps.Projections.Follow(args.Context(), tenant, live.AreaDefinitions, GenerationsFollower, "Rebuilds app projections when an app is upgraded.", []string{t.Subjects(tenant)}, func(e live.Event) error {
		if _, err := deps.Projections.WaitFor(context.Background(), e.TenantID, Projector, e.Target.Key(), e.Seq, 10*time.Second); err != nil {
			return err
		}
		return dropSuperseded(context.Background(), deps, e.TenantID, e.Target.ID)
	})
}
