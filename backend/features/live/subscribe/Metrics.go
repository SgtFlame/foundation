package subscribe

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

// Queries as their readers see them (forge 72b-2): how long until the
// first answer, and how much follows it.
var (
	queries     = metrics.Operation("axiom_query", "Live queries opened, timed to their first answer", "query")
	openQueries = metrics.Gauge("axiom_query_open", "Live queries open now.", "query")
	changes     = metrics.Counter("axiom_query_changes_total", "Changes sent to the readers of live queries.", "query")
)

// measured is a subscription's sink, measuring what passes through it.
type measured struct {
	Sink
	name   string
	tenant uint64
	start  time.Time
	first  sync.Once
	step   *metrics.Timing
}

func measuring(args *OpenArgs) *measured {
	m := &measured{Sink: args.Sink, name: args.Query, tenant: args.Principal.TenantID, start: time.Now()}
	if strings.HasPrefix(m.name, "draft.") {
		m.name = "draft"
	}
	ctx, step := metrics.Begin(args.Context(), metrics.KindQuery, m.name)
	args.Ctx, m.step = ctx, step
	args.Sink = m
	return m
}

func (m *measured) open()   { openQueries.Add(1, m.name) }
func (m *measured) closed() { openQueries.Add(-1, m.name) }

func (m *measured) refused(resp features.ServiceResponse) {
	m.first.Do(func() {
		outcome := "failed"
		switch {
		case resp.ErrorCode == "unknown_query":
			m.name, outcome = "other", "unknown"
		case resp.Code == http.StatusForbidden || resp.Code == http.StatusUnauthorized:
			outcome = "denied"
		case resp.Code < 500:
			outcome = "rejected"
		}
		queries.Done(m.start, m.tenant, outcome, m.name)
		m.step.End(outcome)
	})
}

func (m *measured) Snapshot(data any, pos live.Position) {
	m.first.Do(func() {
		queries.Done(m.start, m.tenant, "ok", m.name)
		m.step.End("ok")
	})
	m.Sink.Snapshot(data, pos)
}

func (m *measured) Change(delta live.Delta, pos live.Position) {
	changes.Inc(m.name)
	m.Sink.Change(delta, pos)
}

func (m *measured) Failed(resp features.ServiceResponse) {
	m.refused(resp)
	m.Sink.Failed(resp)
}
