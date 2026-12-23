// Package operator answers questions about the deployment in the chat
// (forge 72f-1, documentation/Monitoring.md): tools that only read what
// monitoring keeps, the 🩺 Operator chat mode over them, and the graph that
// explains an alert. Prompts and tool lists live in the graphs.
package operator

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/config/services/configservice"
	"github.com/SgtFlame/foundation/backend/features/dataclass"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/logs/services/logsservice"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/monitoring/natsmon"
	"github.com/SgtFlame/foundation/backend/features/monitoring/steps"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

const source = "monitoring"

var log = logging.In("monitoring")

// Deps are what the tools read.
type Deps struct {
	Figures figures.Deps
	NATS    natsmon.QueryDeps
	Steps   steps.Deps
	// Logs searches the logs as whoever asks may read them.
	Logs func() logsservice.Service
	// Records reads the infrastructure app's records; for whoever has
	// checked infra.read.
	Records func(ctx context.Context, q data.Query) []data.Record
	// History lists the settings changed.
	History func(args configservice.HistoryArgs) configservice.HistoryResponse
	// Zone is a person's time zone, and Person their name; "" when unknown.
	Zone   func(ctx context.Context, user uint64) string
	Person func(ctx context.Context, user uint64) string
}

// may says whether a principal operates the deployment. The infra type is
// pinned to the root tenant, which is checked here too, so that the tools
// are nowhere else even where no policy is installed.
func may(args features.ServiceArgs) bool {
	return args.Principal.TenantID == features.RootTenantID &&
		authz.Check(args.Context(), args.Principal, "infra.read", authz.Tenant(args.Principal)).Allowed
}

// Contribute registers the tools, for operators alone, the mode and the
// graphs.
func Contribute(reg *extensions.Registry, deps func() Deps) {
	tools.Sources.Register(reg, tools.Source{Descriptor: extensions.Descriptor{ID: "monitoring", Order: 60, Source: source},
		Tools: func(args features.ServiceArgs) []tools.Tool {
			if !may(args) {
				return nil
			}
			return toolsOf(deps)
		}})
	contributeGraphs(reg)
}

// span is the stretch of time a tool is asked about, in the zone it is
// told in.
type span struct {
	Range    string `json:"range"`
	From     string `json:"from"`
	To       string `json:"to"`
	TimeZone string `json:"timeZone"`
}

const (
	zoneArg = `"timeZone":{"type":"string","description":"The IANA time zone that from and to are in and results are told in, such as America/Chicago; the person's own when left out"}`
	spanArg = `"range":{"type":"string","enum":["1h","1d","1w","30d"],"description":"The last hour, day, week or month up to now"},` +
		`"from":{"type":"string","description":"In place of range: when it begins, such as 2026-12-22 14:00"},"to":{"type":"string","description":"With from: when it ends; now when left out"},` + zoneArg
)

// zone is the one asked for, else the person's, else UTC.
func (d Deps) zone(args features.ServiceArgs, name string) (*time.Location, error) {
	if name == "" && d.Zone != nil && args.Principal.UserID != 0 {
		name = d.Zone(args.Context(), args.Principal.UserID)
		if loc, err := time.LoadLocation(name); err == nil && name != "" {
			return loc, nil
		}
		name = ""
	}
	if name == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%q is not a time zone: use an IANA name such as America/Chicago", name)
	}
	return loc, nil
}

func clock(text string, loc *time.Location, now time.Time) (time.Time, error) {
	if text == "" || text == "now" {
		return now, nil
	}
	if t, err := time.Parse(time.RFC3339, text); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, text, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a time: write it as 2026-12-22 14:00", text)
}

// window reads a span; otherwise is its range when it names none.
func (d Deps) window(args features.ServiceArgs, s span, otherwise string) (figures.Window, *time.Location, error) {
	loc, err := d.zone(args, s.TimeZone)
	if err != nil {
		return figures.Window{}, nil, err
	}
	now := time.Now()
	if s.From == "" && s.To == "" {
		w, ok := figures.WindowOf(cmp.Or(s.Range, otherwise), now)
		if !ok {
			return w, nil, fmt.Errorf("%q is not a range: use 1h, 1d, 1w or 30d, or from and to", s.Range)
		}
		return w, loc, nil
	}
	to, err := clock(s.To, loc, now)
	if err != nil {
		return figures.Window{}, nil, err
	}
	from := to.Add(-time.Hour)
	if s.From != "" {
		if from, err = clock(s.From, loc, now); err != nil {
			return figures.Window{}, nil, err
		}
	}
	if to.After(now) {
		to = now
	}
	w, ok := figures.Between(from, to)
	if !ok {
		return w, nil, fmt.Errorf("from %s to %s is not a stretch of time to look at: at least a minute, at most 400 days, and begun already", when(from, loc), when(to, loc))
	}
	return w, loc, nil
}

func when(t time.Time, loc *time.Location) string { return t.In(loc).Format("2006-01-02 15:04") }
func unix(at float64, loc *time.Location) string  { return when(time.Unix(int64(at), 0), loc) }

// told is a window as a result says it.
func told(w figures.Window, loc *time.Location) map[string]any {
	return map[string]any{"from": when(w.From, loc), "to": when(w.To, loc), "timeZone": loc.String()}
}

// between is a window in a page's address.
func between(w figures.Window) string {
	return strconv.FormatInt(w.From.Unix(), 10) + "-" + strconv.FormatInt(w.To.Unix(), 10)
}

// page is a link to a page of the Monitoring app.
func page(route string) string { return "workbench:monitoring" + route }

// explorer is a link that opens a question in the Explorer.
func explorer(question map[string]any, w figures.Window) string {
	raw, _ := json.Marshal([]any{question})
	return page("/explore/" + base64.URLEncoding.EncodeToString(raw) + "/" + between(w))
}

func logsLink(query string, w figures.Window) string {
	q := url.Values{"query": {query}, "from": {strconv.FormatInt(w.From.Unix(), 10)}, "to": {strconv.FormatInt(w.To.Unix(), 10)}}
	return "workbench:logs/explorer?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}

// seen is what a call looked at, as a passage that the answer can cite and
// a person can open: the chart, the log query, the alert.
func seen(title, text, link string) retrieval.Scored {
	h := fnv.New64a()
	_, _ = h.Write([]byte(link + title))
	id := strconv.FormatUint(h.Sum64(), 36)
	return retrieval.Scored{Segment: retrieval.Segment{SourceID: source, ID: id, Key: id, Title: title, Text: clip(text, 1200),
		Location: retrieval.Location{Link: link}, Class: dataclass.Internal}, Reason: "tool"}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
