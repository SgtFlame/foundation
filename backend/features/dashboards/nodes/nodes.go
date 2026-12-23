// Package dashboardsnodes is the dashboards' Cognition node (forge 48a-1):
// Read widget reads a widget's spec with its dashboard's filters as the
// run's principal, so the widget's live query, the dashboards.query tool
// and a scheduled report give the same groups.
package dashboardsnodes

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/dashboards"
	"github.com/SgtFlame/foundation/backend/features/dashboards/chart"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	recordsnodes "github.com/SgtFlame/foundation/backend/features/records/nodes"
	uinodes "github.com/SgtFlame/foundation/backend/features/ui/nodes"
)

// ReadID is the Read widget node's type id.
const ReadID = "dashboards.read"

// RenderID is the Render chart node's type id (forge 48b-1a).
const RenderID = "dashboards.render"

// NextID is the Next report time node's type id (forge 48b-1b).
const NextID = "dashboards.reportNext"

func contributeNext(reg *extensions.Registry) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: NextID, Source: "dashboards", Order: 970}, Title: "Next report time", Category: "Dashboards",
		Description: "When a scheduled report next goes out after a time: its schedule ({frequency: daily|weekly|monthly, weekday: mon…sun, monthDay: 1…28, hour: 0…23, zone}, as a dashReport record holds it) read in its zone. Gives the time (RFC 3339, UTC), the period (the local date as yyyymmdd, naming that send for a job id) and a label for a subject line; a schedule that is not one gives problem.",
		Example:     "Next report time of the dashReport record after now, into Enqueue job's runAt and an id dash-rep-<id>-<period>",
		Tags:        []string{"dashboards", "report", "schedule", "time"},
		Kinds:       []string{livenodes.KindCommand, livenodes.KindAction, livenodes.KindTrigger, livenodes.KindQuery, cognition.KindFunction, cognition.KindAgent, uinodes.KindHandler},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "schedule", Name: "Schedule", Type: "json", Description: "The schedule, or the dashReport record holding it"},
				{ID: "after", Name: "After", Type: "string", Optional: true, Description: "The time to look after, RFC 3339; the clock when empty"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("at", "At", "string", "When it next goes out, RFC 3339 UTC; empty with a problem"),
				cognition.DataPin("period", "Period", "string", "That send's local date, yyyymmdd"),
				cognition.DataPin("label", "Label", "string", "That date written out, e.g. Monday 14 December 2026"),
				cognition.DataPin("problem", "Problem", "string", "What is wrong with the schedule, or empty"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var s dashboards.Schedule
			raw, _ := json.Marshal(in["schedule"])
			var loose map[string]any
			_ = json.Unmarshal(raw, &loose)
			s.Frequency, _ = loose["frequency"].(string)
			s.Weekday, _ = loose["weekday"].(string)
			s.Zone, _ = loose["zone"].(string)
			s.MonthDay = int(num(loose["monthDay"]))
			s.Hour = int(num(loose["hour"]))
			after := time.Now()
			if v, _ := in["after"].(string); v != "" {
				t, err := time.Parse(time.RFC3339Nano, v)
				if err != nil {
					return cognition.Values{"at": "", "period": "", "label": "", "problem": "after is not an RFC 3339 time"}, "", nil
				}
				after = t
			}
			at, period, label, err := s.Next(after)
			if err != nil {
				return cognition.Values{"at": "", "period": "", "label": "", "problem": err.Error()}, "", nil
			}
			return cognition.Values{"at": at.Format(time.RFC3339), "period": period, "label": label, "problem": ""}, "", nil
		},
	})
}

func num(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case string:
		var f float64
		_, _ = fmt.Sscan(n, &f)
		return f
	}
	return 0
}

// contributeRender registers Render chart; render gives the PNG renderer
// (chart.Child of the server's program; chart.InProcess when nil).
func contributeRender(reg *extensions.Registry, render func() chart.Renderer) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: RenderID, Source: "dashboards", Order: 969}, Title: "Render chart", Category: "Dashboards",
		Description: "Draws a dashboard widget's groups (from Read widget) as an image without a browser, for a report sent by mail or posted to a channel: the widget's kind (stat, bar, stackedBar, line, area, pie, funnel, table) and title, values formatted as its spec's format and currency say, in the dashboard palette. Gives the PNG as base64 (for Upload file with encoding base64) and the same chart as SVG. The PNG is drawn in a child process.",
		Example:     "Render chart of a dashWidget record and Read widget's groups, then Upload file for dashReport with encoding base64",
		Tags:        []string{"dashboards", "chart", "image", "report", "png", "svg"},
		Kinds:       []string{livenodes.KindAction, livenodes.KindTrigger, livenodes.KindConnectorOp, cognition.KindFunction, cognition.KindAgent, uinodes.KindHandler},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "widget", Name: "Widget", Type: "json", Description: "The dashWidget record: its kind, title and spec (measures, format, currency)"},
				{ID: "groups", Name: "Groups", Type: "json", Description: "Read widget's groups: [{key, label, values}]"},
				{ID: "measures", Name: "Measures", Type: "json", Optional: true, Description: "Read widget's measures, naming a metric widget's lines"},
				{ID: "width", Name: "Width", Type: "number", Optional: true, Description: "Its width in points (200 to 2000); 800 when empty. The PNG has twice as many pixels."},
				{ID: "height", Name: "Height", Type: "number", Optional: true, Description: "Its height in points (120 to 2000); 400 when empty"},
				{ID: "dark", Name: "Dark", Type: "bool", Optional: true, Description: "Draw on a dark background"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("png", "PNG", "string", "The chart as a PNG, base64; empty when it could not be drawn"),
				cognition.DataPin("svg", "SVG", "string", "The chart as an SVG document"),
				cognition.DataPin("name", "Name", "string", "A file name made from the title, e.g. pipeline-by-stage.png"),
				cognition.DataPin("problem", "Problem", "string", "Why it could not be drawn, or empty"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var w struct {
				Title string `json:"title"`
				Kind  string `json:"kind"`
				Spec  any    `json:"spec"`
			}
			raw, _ := json.Marshal(in["widget"])
			_ = json.Unmarshal(raw, &w)
			if s, ok := w.Spec.(string); ok { // a json field read as text
				var v any
				if json.Unmarshal([]byte(s), &v) == nil {
					w.Spec = v
				}
			}
			out := cognition.Values{"png": "", "svg": "", "name": fileName(w.Title), "problem": ""}
			if ms, _ := in["measures"].([]any); len(ms) > 0 { // a metric widget's lines (forge 72c-2)
				unit := ""
				if spec, _ := w.Spec.(map[string]any); spec != nil {
					if asked, _ := spec["figures"].(map[string]any); asked != nil {
						unit, _ = asked["unit"].(string)
					}
				}
				w.Kind, w.Spec = "line", map[string]any{"measures": ms, "format": cmp.Or(unit, figures.Count)}
			}
			c, err := chart.FromJSON(w.Kind, w.Title, in["groups"], w.Spec)
			if err != nil {
				out["problem"] = err.Error()
				return out, "", nil
			}
			if v, _ := cognition.Get[float64](in, "width"); v > 0 {
				c.Width = int(v)
			}
			if v, _ := cognition.Get[float64](in, "height"); v > 0 {
				c.Height = int(v)
			}
			c.Dark, _ = cognition.Get[bool](in, "dark")
			out["svg"] = string(chart.SVG(c))
			r := chart.Renderer(chart.InProcess)
			if render != nil {
				if got := render(); got != nil {
					r = got
				}
			}
			ctx := x.ServiceArgs.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			b, err := r(ctx, c)
			if err != nil {
				out["problem"] = err.Error()
				return out, "", nil
			}
			out["png"] = base64.StdEncoding.EncodeToString(b)
			return out, "", nil
		},
	})
}

var unsafeName = regexp.MustCompile(`[^a-z0-9]+`)

func fileName(title string) string {
	n := strings.Trim(unsafeName.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(n) > 60 {
		n = strings.Trim(n[:60], "-")
	}
	if n == "" {
		n = "chart"
	}
	return n + ".png"
}

// Option gives the nodes what only a server has.
type Option func(*options)

type options struct {
	render  func() chart.Renderer
	figures func() figures.Deps
}

// WithRender gives Render chart its PNG renderer (a server's chart.Child;
// in process when left out, as in tests).
func WithRender(render func() chart.Renderer) Option { return func(o *options) { o.render = render } }

// WithFigures lets Read widget read metric widgets (forge 72c-2).
func WithFigures(deps func() figures.Deps) Option { return func(o *options) { o.figures = deps } }

// Contribute registers the nodes; deps gives the records' dependencies.
func Contribute(reg *extensions.Registry, deps func() data.Deps, opts ...Option) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	contributeNext(reg)
	contributeRender(reg, o.render)
	contributeDrill(reg, deps)
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: ReadID, Source: "dashboards", Order: 968}, Title: "Read widget", Category: "Dashboards", Volatile: true,
		Description: "Reads a dashboard widget's query spec ({entity, where?, filter?, groupBy?, bucket?, measures?, dateField?, ownerField?}) with its dashboard's filters (range, person, zone) as the run's principal, as records.aggregate does: the groups, the request it ran, and when the date range next moves. A spec that does not fit its entity type gives problem and no groups instead of failing. A spec of figures ({figures: {expr or logs, legend?, unit?, before?}}, a metric widget) reads what the deployment measured over the range instead, for those who may see it, with the lines as figures and the groups by time. In a query graph it runs again when the records change; wire rerunAt to Rerun at for the range.",
		Example:     "Read widget of a dashWidget's spec and its dashDashboard, into Return {groups, problem}",
		Tags:        []string{"dashboards", "aggregate", "chart", "records"},
		Kinds:       []string{livenodes.KindQuery, livenodes.KindAction, livenodes.KindTrigger, cognition.KindFunction, cognition.KindAgent},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "spec", Name: "Spec", Type: "json", Description: "The widget's query spec"},
				{ID: "dashboard", Name: "Dashboard", Type: "json", Optional: true, Description: "The dashboard record (range, person, zone); no filters when empty"},
				{ID: "now", Name: "Now", Type: "string", Optional: true, Description: "The moment the range is read at, RFC 3339; the clock when empty"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("groups", "Groups", "json", "[{key, label, values}], ordered by key; label names the key (a related record's title, a person's name, an option's name, else the key as text, None for no value); values keyed by each measure's as (count, sum_<field> …)"),
				cognition.DataPin("request", "Request", "json", "The records.aggregate request it ran"),
				cognition.DataPin("problem", "Problem", "string", "Why the spec cannot be read, or empty"),
				cognition.DataPin("rerunAt", "Rerun at", "string", "When the date range next moves, or more was measured (RFC 3339), or empty"),
				cognition.DataPin("figures", "Figures", "json", "A metric widget's lines, for chart.timeSeries: {from, to, step, away, series, before, marks, problem}; null for any other"),
				cognition.DataPin("measures", "Measures", "json", "A metric widget's lines as its groups' values name them, [{as, label}], for Render chart; null for any other"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var s dashboards.Spec
			var f dashboards.Filters
			raw, _ := json.Marshal(in["spec"])
			if err := json.Unmarshal(raw, &s); err != nil {
				return problem("the spec is not a query spec: " + err.Error()), "", nil
			}
			raw, _ = json.Marshal(in["dashboard"])
			_ = json.Unmarshal(raw, &f)
			now := time.Now()
			if v, _ := in["now"].(string); v != "" {
				t, err := time.Parse(time.RFC3339Nano, v)
				if err != nil {
					return problem("now is not an RFC 3339 time"), "", nil
				}
				now = t
			}
			if s.Figures != nil {
				if o.figures == nil {
					return problem("figures are not kept here"), "", nil
				}
				got, err := dashboards.ReadFigures(x.ServiceArgs, o.figures(), *s.Figures, f, now)
				if err != nil {
					return problem(err.Error()), "", nil
				}
				var lines any
				raw, _ = json.Marshal(got)
				_ = json.Unmarshal(raw, &lines)
				out := cognition.Values{"groups": got.Groups, "request": map[string]any{"figures": s.Figures}, "problem": got.Away, "rerunAt": "", "figures": lines, "measures": got.Measures}
				if got.Problem != nil {
					out["problem"] = got.Problem.Message
				}
				if !got.Next.IsZero() {
					out["rerunAt"] = got.Next.UTC().Format(time.RFC3339)
				}
				return out, "", nil
			}
			d := deps().For(x.ServiceArgs)
			recordsnodes.Watch(x, d, s.Entity)
			if err := recordsnodes.MayRead(x, s.Entity); err != nil {
				return problem("you may not read " + s.Entity), "", nil
			}
			q, next, err := dashboards.Request(x.ServiceArgs, d, s, f, now)
			if err != nil {
				return problem(err.Error()), "", nil
			}
			sum, err := data.Summarize(x.ServiceArgs, d, q)
			if err != nil {
				return problem(err.Error()), "", nil
			}
			labels := dashboards.Labels(x.ServiceArgs, d, q, sum.Groups)
			groups := []any{}
			for _, g := range sum.Groups {
				var key, values any
				_ = json.Unmarshal(g.Key, &key)
				raw, _ := json.Marshal(g.Values)
				_ = json.Unmarshal(raw, &values)
				label, ok := labels[string(g.Key)]
				if !ok {
					label = labelOf(key)
				}
				groups = append(groups, map[string]any{"key": key, "label": label, "values": values})
			}
			var req any
			raw, _ = json.Marshal(q)
			_ = json.Unmarshal(raw, &req)
			at := ""
			if !next.IsZero() {
				at = next.UTC().Format(time.RFC3339)
			}
			return cognition.Values{"groups": groups, "request": req, "problem": "", "rerunAt": at, "figures": nil, "measures": nil}, "", nil
		},
	})
}

func labelOf(key any) string {
	switch k := key.(type) {
	case nil:
		return "None"
	case string:
		return k
	case bool:
		if k {
			return "Yes"
		}
		return "No"
	}
	b, _ := json.Marshal(key)
	return string(b)
}

func problem(p string) cognition.Values {
	return cognition.Values{"groups": []any{}, "request": nil, "problem": p, "rerunAt": "", "figures": nil, "measures": nil}
}

// DrillID is Widget records' type.
const DrillID = "dashboards.drill"

// contributeDrill registers Widget records (forge 48b-2a): the records
// behind one group of a widget, as the run's principal reads them.
func contributeDrill(reg *extensions.Registry, deps func() data.Deps) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: DrillID, Source: "dashboards", Order: 971}, Title: "Widget records", Category: "Dashboards", Volatile: true,
		Description: "The records behind one group of a dashboard widget (a bar, a slice, a row), as the run's principal may read them: the widget's spec with its dashboard's filters, narrowed to the records whose groupBy value is the group's key (an item of a list field, the period a bucket starts on, or none for null), newest change first. A spec or key that does not fit gives problem and no records instead of failing.",
		Example:     "Widget records of a dashWidget's spec, its dashDashboard and the key a person clicked, into a Record table",
		Tags:        []string{"dashboards", "drill-down", "records"},
		Kinds:       []string{livenodes.KindQuery, livenodes.KindAction, livenodes.KindTrigger, cognition.KindFunction, cognition.KindAgent},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "spec", Name: "Spec", Type: "json", Description: "The widget's query spec"},
				{ID: "dashboard", Name: "Dashboard", Type: "json", Optional: true, Description: "The dashboard record (range, person, zone); no filters when empty"},
				{ID: "key", Name: "Key", Type: "json", Optional: true, Description: "The group's key as Read widget gives it; null for the group of records without a value"},
				{ID: "limit", Name: "Limit", Type: "number", Optional: true, Description: "At most this many records (100 when empty, at most 500)"},
				{ID: "now", Name: "Now", Type: "string", Optional: true, Description: "The moment the range is read at, RFC 3339; the clock when empty"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("records", "Records", "json", "The records behind the group, newest change first, each with its title as _title"),
				cognition.DataPin("entity", "Entity", "string", "The entity type they are records of"),
				cognition.DataPin("more", "More", "bool", "Whether more records are behind the group than the limit"),
				cognition.DataPin("problem", "Problem", "string", "Why they cannot be read, or empty"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			fail := func(p string) (cognition.Values, string, error) {
				return cognition.Values{"records": []any{}, "entity": "", "more": false, "problem": p}, "", nil
			}
			var s dashboards.Spec
			var f dashboards.Filters
			raw, _ := json.Marshal(in["spec"])
			if err := json.Unmarshal(raw, &s); err != nil {
				return fail("the spec is not a query spec: " + err.Error())
			}
			raw, _ = json.Marshal(in["dashboard"])
			_ = json.Unmarshal(raw, &f)
			now := time.Now()
			if v, _ := in["now"].(string); v != "" {
				t, err := time.Parse(time.RFC3339Nano, v)
				if err != nil {
					return fail("now is not an RFC 3339 time")
				}
				now = t
			}
			limit := 0
			if n, ok := in["limit"].(float64); ok {
				limit = int(n)
			}
			key, _ := json.Marshal(in["key"])
			d := deps().For(x.ServiceArgs)
			recordsnodes.Watch(x, d, s.Entity)
			if err := recordsnodes.MayRead(x, s.Entity); err != nil {
				return fail("you may not read " + s.Entity)
			}
			q, err := dashboards.Drill(x.ServiceArgs, d, s, f, now, key, limit)
			if err != nil {
				return fail(err.Error())
			}
			res, err := data.Find(x.ServiceArgs, d, q)
			if err != nil {
				return fail(err.Error())
			}
			e, _ := data.Entity(x.ServiceArgs, d.Projections, s.Entity)
			recs := make([]any, 0, len(res.Records))
			for _, r := range res.Records {
				r = maps.Clone(r)
				if t := records.TitleOf(e, r); t != "" { // named for a view that knows nothing of the type
					r[data.MetaTitle], _ = json.Marshal(t)
				}
				var v any
				raw, _ = json.Marshal(r)
				_ = json.Unmarshal(raw, &v)
				recs = append(recs, v)
			}
			return cognition.Values{"records": recs, "entity": s.Entity, "more": res.Next != "", "problem": ""}, "", nil
		},
	})
}
