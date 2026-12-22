// Package alerts tells people when something about the deployment is wrong
// (forge 72d-1, documentation/Monitoring.md): rules over the figures and
// logs, each opening an alert for what breaks it and closing it once all is
// well, and telling whoever runs the deployment once. Rules, alerts, quiet
// times and contacts are records of the root tenant's infrastructure app.
package alerts

import (
	"context"
	_ "embed"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

var log = logging.In("alerts")

// The entity types, of the infrastructure library app.
const (
	EntityRule    = "monRule"
	EntityAlert   = "monAlert"
	EntityQuiet   = "monQuiet"
	EntityContact = "monContact"
)

// Rule is a monRule as it is judged.
type Rule struct {
	ID       string   `json:"_id"`
	Title    string   `json:"title"`
	Enabled  bool     `json:"enabled"`
	Kind     string   `json:"kind"` // metric, log or own
	Expr     string   `json:"expr"`
	When     string   `json:"when"` // above or below
	Limit    float64  `json:"limit"`
	Urgent   *float64 `json:"urgentLimit"`
	Unit     string   `json:"unit"`
	Hold     float64  `json:"holdSeconds"`
	Close    float64  `json:"closeSeconds"`
	Severity string   `json:"severity"`
	Advice   string   `json:"advice"`
	Problem  string   `json:"problem"`
	Builtin  string   `json:"builtin"`
}

const (
	urgent = "urgent"
	soon   = "soon"
)

// breaks says whether a figure is past a limit.
func (r Rule) breaks(v, limit float64) bool {
	if math.IsNaN(v) {
		return false
	}
	if r.When == "below" {
		return v < limit
	}
	return v > limit
}

// severity is how urgent a figure past the limit is.
func (r Rule) severity(v float64) string {
	if r.Severity == urgent || r.Urgent != nil && r.breaks(v, *r.Urgent) {
		return urgent
	}
	return soon
}

func (r Rule) hold() time.Duration  { return length(r.Hold) }
func (r Rule) close() time.Duration { return length(r.Close) }

// maxLength bounds how far back a rule is judged at each look.
const maxLength = 6 * time.Hour

func length(seconds float64) time.Duration {
	return min(max(0, time.Duration(seconds)*time.Second), maxLength)
}

// spell is a time a rule was broken: since when, when that had lasted long
// enough to be an alert, and when it closed (zero: it has not).
type spell struct {
	since, opened, closed time.Time
	worst                 float64
}

// play goes through a thing's figures from one time to another as they
// came, a step at a time, and gives the alerts they open. open is whether
// one was open at the start: it is the first given, and only its closing
// means anything. A single missing figure says nothing; two in a row are
// taken for all well, since much that is fine has no figure.
func (r Rule) play(points []figures.Point, open bool, from, to time.Time, step time.Duration) []spell {
	n := int(to.Sub(from)/step) + 1
	at := make([]float64, n)
	for i := range at {
		at[i] = math.NaN()
	}
	for _, p := range points {
		if i := int(math.Round((p[0] - float64(from.Unix())) / step.Seconds())); i >= 0 && i < n {
			at[i] = p[1]
		}
	}
	var out []spell
	if open {
		out = append(out, spell{})
	}
	var began time.Time // of being past the limit without a break
	last := from        // when it last was
	for i, v := range at {
		now := from.Add(time.Duration(i) * step)
		if math.IsNaN(v) && i > 0 && !math.IsNaN(at[i-1]) && i < n-1 {
			continue
		}
		if r.breaks(v, r.Limit) {
			if began.IsZero() {
				began = now
			}
			last = now
			if open {
				s := &out[len(out)-1]
				if s.opened.IsZero() || r.When == "below" && v < s.worst || r.When != "below" && v > s.worst {
					s.worst = v
				}
			} else if now.Sub(began) >= r.hold() {
				open = true
				out = append(out, spell{since: began, opened: now, worst: v})
			}
			continue
		}
		began = time.Time{}
		if open && now.Sub(last) >= r.close() {
			open = false
			out[len(out)-1].closed = now
		}
	}
	return out
}

//go:embed rules.json
var builtinJSON []byte

// Builtin is a rule as a release ships it.
type Builtin struct {
	Name   string         `json:"name"`
	Values map[string]any `json:"values"`
}

// Builtins are this release's rules.
func Builtins() ([]Builtin, error) {
	var out []Builtin
	return out, log.Wrap(json.Unmarshal(builtinJSON, &out))
}

// BuiltinRecord is a built-in rule's record id.
func BuiltinRecord(name string) string { return "builtin_" + name }

// rootArgs act as the root tenant's service principal.
func rootArgs(ctx context.Context) features.ServiceArgs {
	return features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(features.RootTenantID)}
}

// Seed keeps the built-in rules' records as the release ships them. A
// missing one is made. One nobody changed takes the release's new values;
// one somebody did keeps theirs and is marked, for a person to compare and
// go back. Turning a rule off is not a change to it: it stays off and
// follows the release. Every process may do this at once, since each
// change is keyed by what it changes to.
func Seed(ctx context.Context, d data.Deps, rules []Builtin) error {
	if err := d.Projections.Settle(ctx, features.RootTenantID, "records.record"); err != nil {
		return log.Wrap(err)
	}
	for _, b := range rules {
		id := BuiltinRecord(b.Name)
		raw, _ := json.Marshal(b.Values)
		key := ctl.ScriptKey(ctl.HashOf(raw))[7:23]
		r, _, err := data.Get(rootArgs(ctx), d, EntityRule, id)
		if err != nil {
			return log.Wrap(err)
		}
		if r == nil {
			values := map[string]any{"enabled": true, "builtin": b.Name, "builtinValues": b.Values, "builtinChanged": false}
			for k, v := range b.Values {
				values[k] = v
			}
			if err := create(ctx, d, EntityRule, id, "mon-rule-"+b.Name+"-"+key, values); err != nil {
				return err
			}
			continue
		}
		var was map[string]any
		_ = json.Unmarshal(r["builtinValues"], &was)
		if same(was, b.Values) {
			continue
		}
		set := map[string]any{"builtinValues": b.Values}
		if edited(r, was) && edited(r, b.Values) {
			set["builtinChanged"] = true
		} else {
			set["builtinChanged"] = false
			for k := range was { // what the release no longer sets
				set[k] = nil
			}
			for k, v := range b.Values {
				set[k] = v
			}
		}
		if err := update(ctx, d, EntityRule, id, "mon-rule-"+b.Name+"-"+key, set); err != nil {
			return err
		}
	}
	return nil
}

// edited says whether a rule's record has other values than the shipped.
func edited(r data.Record, shipped map[string]any) bool {
	for k, v := range shipped {
		var have any
		_ = json.Unmarshal(r[k], &have)
		if !same(have, v) {
			return true
		}
	}
	return false
}

func same(a, b any) bool {
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	return string(ra) == string(rb)
}

// create makes a record under an id every process would give it: one made
// already is left as it is.
func create(ctx context.Context, d data.Deps, entity, id, command string, values map[string]any) error {
	raw, _ := json.Marshal(map[string]any{"entity": entity, "values": values})
	res := d.Bus.Execute(bus.Request{ServiceArgs: rootArgs(ctx), ID: command, Type: "record.create", Target: id, Args: raw, Actor: "monitoring"})
	if res.Common.Code < 300 {
		return nil
	}
	if r, _, _ := data.Get(rootArgs(ctx), d, entity, id); r != nil {
		return nil
	}
	return log.Code("not_kept").Errorf("cannot keep %s %s: %s", entity, id, reason(res))
}

// update writes the fields that differ.
func update(ctx context.Context, d data.Deps, entity, id, command string, set map[string]any) error {
	r, _, err := data.Get(rootArgs(ctx), d, entity, id)
	if err != nil || r == nil {
		return log.Wrap(err) // gone: nothing to write
	}
	changes := map[string]json.RawMessage{}
	for k, v := range set {
		raw, _ := json.Marshal(v)
		if have := string(r[k]); have != string(raw) && !(v == nil && have == "") {
			changes[k] = raw
		}
	}
	if len(changes) == 0 {
		return nil
	}
	raw, _ := json.Marshal(map[string]any{"entity": entity, "set": changes})
	res := d.Bus.Execute(bus.Request{ServiceArgs: rootArgs(ctx), ID: command, Type: "record.update", Target: id, Args: raw, Actor: "monitoring"})
	if res.Common.Code >= 300 && res.Common.ErrorCode != "record_not_found" {
		return log.Code("not_kept").Errorf("cannot change %s %s: %s", entity, id, reason(res))
	}
	return nil
}

func reason(res bus.Result) string {
	parts := []string{res.Common.Message}
	for _, p := range res.Problems {
		parts = append(parts, p.Path+" "+p.Message)
	}
	return strings.Join(parts, "; ")
}

// read gives an entity type's records as values of T.
func read[T any](ctx context.Context, d data.Deps, q data.Query) ([]T, error) {
	res, err := data.Find(rootArgs(ctx), d, q)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(res.Records))
	for _, r := range res.Records {
		raw, err := json.Marshal(r)
		if err != nil {
			return nil, log.Wrap(err)
		}
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			log.Warn(ctx, "a %s cannot be read: %v", q.Entity, err)
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

// Limits are the built-in rules' limits by name, as they stand, for the
// pages to draw and judge by.
func Limits(ctx context.Context, d data.Deps) map[string]float64 {
	out := map[string]float64{}
	rules, err := read[Rule](ctx, d, data.Query{Entity: EntityRule})
	if err != nil {
		return out
	}
	for _, r := range rules {
		if r.Builtin != "" {
			out[r.Builtin] = r.Limit
		}
	}
	return out
}

func text(n int) string { return strconv.Itoa(n) }

func remove(ctx context.Context, d data.Deps, entity, id string) error {
	raw, _ := json.Marshal(map[string]any{"entity": entity})
	res := d.Bus.Execute(bus.Request{ServiceArgs: rootArgs(ctx), ID: "mon-old-" + id, Type: "record.delete", Target: id, Args: raw, Actor: "monitoring"})
	if res.Common.Code >= 300 && res.Common.ErrorCode != "record_not_found" {
		return log.Code("not_kept").Errorf("cannot remove %s %s: %s", entity, id, reason(res))
	}
	return nil
}
