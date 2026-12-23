package alerts

import (
	"context"
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features/records/data"
)

const (
	// explainsAnHour is how many alerts are explained by themselves in an
	// hour: when much breaks at once, one explanation tells of the rest,
	// and each costs a model's work.
	explainsAnHour = 4
	// explainWithin is how old an alert may be when it is first explained
	// by itself, so that turning this on explains nothing old.
	explainWithin = 15 * time.Minute
	// explainAfter lets the figures and the logs of its beginning arrive.
	explainAfter = time.Minute
)

// explain has urgent alerts explained by themselves, once each, where that
// is turned on (forge 72f-1).
func (e *Engine) explain(ctx context.Context, now time.Time) error {
	if e.Deps.Explain == nil || !e.Deps.Explain.On(ctx) || e.Deps.Held != nil && e.Deps.Held() {
		return nil
	}
	d := e.Deps.Records
	recent, err := read[alert](ctx, d, data.Query{Entity: EntityAlert, Limit: 200, Filter: &data.Filter{Or: []data.Filter{
		{Field: "explainAskedAt", Op: "gt", Value: stamp(now.Add(-time.Hour))},
		{And: []data.Filter{
			{Field: "openedAt", Op: "gt", Value: stamp(now.Add(-explainWithin))},
			{Field: "severity", Op: "eq", Value: json.RawMessage(`"` + urgent + `"`)},
			{Field: "state", Op: "in", Value: json.RawMessage(`["open","seen"]`)}}},
	}}})
	if err != nil {
		return err
	}
	left := explainsAnHour
	for _, a := range recent {
		if a.ExplainAskedAt != nil && now.Sub(*a.ExplainAskedAt) < time.Hour {
			left--
		}
	}
	for _, a := range recent {
		if left <= 0 {
			return nil
		}
		if a.ExplainAskedAt != nil || a.State == "closed" || a.Severity != urgent || now.Sub(a.OpenedAt) < explainAfter {
			continue
		}
		// The job's id is the alert's, so it is asked for once whichever
		// process looks
		if err := e.Deps.Explain.Ask(ctx, a.ID); err != nil {
			return err
		}
		if err := update(ctx, d, EntityAlert, a.ID, "mon-explain-"+a.ID, map[string]any{"explainAskedAt": now.UTC()}); err != nil {
			return err
		}
		left--
	}
	return nil
}

// Explainer explains alerts by themselves: whether it is wanted, and
// asking for one.
type Explainer struct {
	On  func(ctx context.Context) bool
	Ask func(ctx context.Context, alert string) error
}
