// Package dashboardsnodes is the dashboards' Cognition node (forge 48a-1):
// Read widget reads a widget's spec with its dashboard's filters as the
// run's principal, so the widget's live query, the dashboards.query tool
// and a scheduled report give the same groups.
package dashboardsnodes

import (
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/dashboards"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	recordsnodes "github.com/SgtFlame/foundation/backend/features/records/nodes"
)

// ReadID is the Read widget node's type id.
const ReadID = "dashboards.read"

// Contribute registers the node; deps gives the records' dependencies.
func Contribute(reg *extensions.Registry, deps func() data.Deps) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: ReadID, Source: "dashboards", Order: 968}, Title: "Read widget", Category: "Dashboards", Volatile: true,
		Description: "Reads a dashboard widget's query spec ({entity, where?, filter?, groupBy?, bucket?, measures?, dateField?, ownerField?}) with its dashboard's filters (range, person, zone) as the run's principal, as records.aggregate does: the groups, the request it ran, and when the date range next moves. A spec that does not fit its entity type gives problem and no groups instead of failing. In a query graph it runs again when the records change; wire rerunAt to Rerun at for the range.",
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
				cognition.DataPin("rerunAt", "Rerun at", "string", "When the date range next moves (RFC 3339), or empty"),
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
			return cognition.Values{"groups": groups, "request": req, "problem": "", "rerunAt": at}, "", nil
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
	return cognition.Values{"groups": []any{}, "request": nil, "problem": p, "rerunAt": ""}
}
