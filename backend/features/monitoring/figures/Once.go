package figures

import (
	"context"
	"time"
)

// What the queries tell, read once, for whoever has checked that the
// reader may see figures (forge 72f-1: the operator's tools).

// Health is how each part was at a time, now or before.
func (d Deps) Health(ctx context.Context, at time.Time) Health { return d.health(ctx, at) }

// Metrics are those there are.
func (d Deps) Metrics(ctx context.Context, now time.Time) MetricsResult { return d.catalog(ctx, now) }

// Labels are a metric's labels with their values of the last day.
func (d Deps) Labels(ctx context.Context, metric string, now time.Time) LabelsResult {
	return d.labels(ctx, metric, now)
}

// Marks are what happened in a window: servers started, infrastructure
// runs, urgent alerts.
func (d Deps) Marks(ctx context.Context, w Window) []Mark { return d.marks(ctx, w) }
