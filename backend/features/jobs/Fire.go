package jobs

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
)

// Fire runs an app's On schedule trigger soon, beside its schedule, when
// something it keeps in step has changed (forge 88e: the Nexus audience
// sweep when a group changes). It starts in about two seconds, once every
// process has dropped what it remembers of the change, and several calls
// within a second start it once. Nothing happens where the app is not
// installed or has no such trigger.
func (r *Runner) Fire(args features.ServiceArgs, app, trigger string) error {
	tenant := args.Principal.TenantID
	in, ok := installs.Running(args.Context(), r.d.Projections, tenant, app)
	if !ok {
		return nil
	}
	_, g, ok := in.Version.Trigger(trigger)
	if !ok {
		return nil
	}
	at := time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	due := at.Format(time.RFC3339)
	inputs, _ := json.Marshal(map[string]any{"event": map[string]any{"time": due}, "time": due})
	_, err := r.Enqueue(args, Request{ID: fmt.Sprintf("fire-%s-%s-%d", app, trigger, at.Unix()), Graph: g.ID, Event: livenodes.OnSchedule, Trigger: trigger, App: app,
		Inputs: inputs, As: features.AppPrincipal(tenant, app).Ref(), Key: "trigger:" + app + "/" + trigger, RunAt: at})
	return err
}
