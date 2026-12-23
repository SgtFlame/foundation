// Package vitals takes in how long Axiom takes as people's browsers see it
// (forge 72e-2, documentation/Monitoring.md): counts of what the browser
// timed itself (frontend/common/src/logging/vitals.ts), once a minute from
// each window. A browser may say anything, so only names from a list are
// taken, and few of them at a time.
package vitals

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/metrics"
)

var log = logging.In("monitoring").Tags("vitals")

var (
	seconds = metrics.Histogram("axiom_browser_seconds", "How long people waited, timed by their browsers: operation is start (until Axiom can be used), open (an app or tab, until it is drawn), click (until its change shows), roundtrip (to the server and back), return (the live connection, after a break) or blocked (the page did nothing else); type is the kind of screen.",
		"operation", "app", "type")
	happened = metrics.Counter("axiom_browser_events_total", "What went wrong in people's browsers: operation is error (a fault in our code there) or break (the live connection was lost).",
		"operation", "app", "type")
	clicks       = metrics.Counter("axiom_browser_tenant_clicks_total", "Clicks timed until their change showed, by tenant.", "tenant")
	clickSeconds = metrics.Counter("axiom_browser_tenant_click_seconds_total", "The time from clicks until their change showed, together, by tenant.", "tenant")
)

// Call is the live call browsers report with.
const Call = "monitoring.vitals"

// What a report may name.
var (
	timed   = []string{"start", "open", "click", "roundtrip", "return", "blocked"}
	counted = []string{"error", "break"}
	screens = []string{"phone", "tablet", "desktop"}
	shells  = []string{"workbench", "guest"}
)

const (
	// Apart is how long the server waits between two reports of a
	// connection.
	Apart = 30 * time.Second
	// growth and lastBucket are the browser's buckets: bucket n holds what
	// took up to growth^n ms.
	growth     = 1.25
	lastBucket = 60
	// maxRows and maxCount are far more than a window measures in a minute.
	maxRows  = 100
	maxCount = 1000
)

// Row is one thing measured in one app on one kind of screen.
type Row struct {
	What  string         `json:"what"`
	App   string         `json:"app"`
	On    string         `json:"on"`
	Times map[string]int `json:"times"`
	Count int            `json:"count"`
}

// Report is the call's arguments.
type Report struct {
	Rows []Row `json:"rows"`
}

// Deps are what taking a report in needs.
type Deps struct {
	// App tells whether an app exists: one whose pages this process opened.
	App func(id string) bool
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// Contribute registers the call. Guests may make it: how long Axiom takes
// for them is as much our concern.
func Contribute(reg *extensions.Registry, d Deps) {
	if d.Now == nil {
		d.Now = time.Now
	}
	last := reports{at: map[string]time.Time{}}
	live.Calls.Register(reg, live.Call{
		Descriptor:  extensions.Descriptor{ID: Call, Source: "monitoring"},
		Title:       "Report how long things took",
		Description: "A browser's own counts of how long opening Axiom, its apps and clicks took, by app and kind of screen, once a minute. It never says what was on a page.",
		Guests:      true,
		Run: func(c live.CallRun) *features.ServiceResponse {
			if c.Principal.Kind != features.PrincipalUser {
				return c.Fail(http.StatusForbidden, log.Code("not_a_person").Public("only a person's browser reports").Errorf("a report from a %s", c.Principal.Kind))
			}
			if !last.may(c.Connection, d.Now()) {
				return c.Fail(http.StatusTooManyRequests, log.Code("too_soon").Public("a window reports at most every 30 seconds").Errorf("connection %s reported too soon", c.Connection))
			}
			var r Report
			if err := json.Unmarshal(c.Args, &r); err != nil {
				return c.Fail(http.StatusBadRequest, log.Code("bad_report").Public("the report cannot be read").Wrap(err))
			}
			d.take(c.Principal.TenantID, r)
			return nil
		},
	})
}

// take counts what the report may say and drops the rest.
func (d Deps) take(tenant uint64, r Report) {
	for _, row := range r.Rows[:min(len(r.Rows), maxRows)] {
		if !slices.Contains(screens, row.On) || !slices.Contains(shells, row.App) && (d.App == nil || !d.App(row.App)) {
			continue
		}
		switch {
		case slices.Contains(counted, row.What):
			if row.Count > 0 {
				happened.Add(float64(min(row.Count, maxCount)), row.What, row.App, row.On)
			}
		case slices.Contains(timed, row.What):
			left := maxCount
			for b, n := range row.Times {
				i, err := strconv.Atoi(b)
				if err != nil || i < 0 || i > lastBucket || n <= 0 {
					continue
				}
				n = min(n, left)
				left -= n
				took := middle(i)
				for range n {
					seconds.Observe(took, row.What, row.App, row.On)
				}
				if row.What == "click" && n > 0 {
					clicks.Add(float64(n), metrics.Tenant(tenant))
					clickSeconds.Add(took*float64(n), metrics.Tenant(tenant))
				}
			}
		}
	}
}

// middle is the time a bucket's are taken to have been, in seconds: at
// most an eighth off.
func middle(bucket int) float64 {
	return math.Pow(growth, float64(bucket)-0.5) / 1000
}

// reports are when each connection last reported.
type reports struct {
	mu sync.Mutex
	at map[string]time.Time
}

func (r *reports) may(connection string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now.Sub(r.at[connection]) < Apart {
		return false
	}
	if len(r.at) >= 1000 { // those who left
		for c, t := range r.at {
			if now.Sub(t) >= Apart {
				delete(r.at, c)
			}
		}
	}
	r.at[connection] = now
	return true
}
