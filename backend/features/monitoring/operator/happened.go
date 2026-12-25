package operator

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/config/services/configservice"
	"github.com/SgtFlame/foundation/backend/features/monitoring/alerts"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/monitoring/natsmon"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// oldest is how long the oldest message each consumer has not finished has
// waited; it has a value only while the consumer is behind.
const oldest = `max(axiom_nats_consumer_oldest_seconds) by (tenant, type, consumer)`

// late is a consumer that was behind for a while.
type late struct {
	Consumer string `json:"consumer"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	About    string `json:"about,omitempty"`
	Stream   string `json:"stream,omitempty"`
	Tenant   string `json:"tenant,omitempty"`
	From     string `json:"from"`
	To       string `json:"to"` // "still behind" at the window's end
	Lasted   string `json:"lasted"`
	Oldest   string `json:"oldest"` // how long the oldest message had waited, at worst
	link     string
	secs     float64
}

// spells are the stretches in which a line had a value.
func spells(points []figures.Point, step time.Duration) [][2]float64 {
	var out [][2]float64
	gap := 2*step.Seconds() + 60
	for _, p := range points {
		if p[1] <= 0 {
			continue
		}
		if n := len(out); n > 0 && p[0]-out[n-1][1] <= gap {
			out[n-1][1] = p[0]
		} else {
			out = append(out, [2]float64{p[0], p[0]})
		}
	}
	return out
}

func (d Deps) nats(call tools.Call) (tools.Result, error) {
	a, err := tools.Decode[struct {
		span
		Tenant, Search string
	}](call)
	if err != nil {
		return tools.Result{}, err
	}
	w, loc, err := d.window(call.ServiceArgs, a.span, "1h")
	if err != nil {
		return tools.Result{}, err
	}
	ctx := call.Context()
	// the names and what each consumer is for, from the table as it is now
	table, err := natsmon.Read(ctx, d.NATS, natsmon.Params{Tenant: a.Tenant, Limit: 2000})
	if err != nil {
		return tools.Result{}, err
	}
	type known struct {
		s natsmon.Stream
		c natsmon.Consumer
	}
	names := map[string]known{}
	for _, s := range table.Streams {
		for _, c := range s.Consumers {
			for _, n := range []string{c.Name, c.Title} {
				names[fmt.Sprintf("%d/%s/%s", s.Tenant, c.Kind, n)] = known{s, c}
			}
		}
	}
	window := between(w)
	fill := func(l *late, tenant, kind, consumer string) {
		l.Consumer, l.Name, l.Kind = consumer, consumer, kind
		if k, ok := names[tenant+"/"+kind+"/"+consumer]; ok {
			l.Name, l.About, l.Stream, l.Tenant = k.c.Title, k.c.About, k.s.Title, k.s.TenantName
			l.link = page("/stream/" + fmt.Sprintf("%d~%s~%s", k.s.Tenant, k.s.Kind, k.s.Name) + "/" + window)
		}
		if l.Tenant == "" && tenant != "0" {
			l.Tenant = "tenant " + tenant
			if d.Figures.Names != nil {
				l.Tenant = cmp.Or(d.Figures.Names(ctx).Tenants[tenant], l.Tenant)
			}
		}
	}
	matches := func(l late) bool {
		return a.Search == "" || strings.Contains(strings.ToLower(l.Consumer+" "+l.Name+" "+l.Stream+" "+l.Tenant), strings.ToLower(a.Search))
	}

	now := []map[string]any{}
	for _, s := range table.Streams {
		for _, c := range s.Consumers {
			if !c.Behind {
				continue
			}
			l := late{}
			fill(&l, fmt.Sprint(s.Tenant), c.Kind, c.Name)
			if !matches(l) {
				continue
			}
			one := map[string]any{"consumer": c.Name, "name": c.Title, "kind": c.Kind, "stream": s.Title, "tenant": s.TenantName, "waiting": c.Pending, "handedOut": c.AckPending, "again": c.Redelivered,
				"oldest": figures.Say(c.OldestSeconds, "seconds"), "streamPerSecond": figures.Say(s.PerSecond, "rate")}
			if c.Since != nil {
				one["since"] = when(*c.Since, loc)
			}
			now = append(now, one)
		}
	}

	was, r := []late{}, d.Figures.Over(ctx, call.ServiceArgs, figures.RangeParams{Panels: []figures.Panel{{Key: "late", Expr: oldest}}}, w)
	for _, s := range r.Panels["late"].Series {
		tenant := s.Labels["tenant"]
		if a.Tenant != "" && tenant != a.Tenant {
			continue
		}
		for _, at := range spells(s.Points, w.Step) {
			l := late{From: unix(at[0], loc), To: unix(at[1], loc), secs: at[1] - at[0]}
			worst := 0.0
			for _, p := range s.Points {
				if p[0] >= at[0] && p[0] <= at[1] {
					worst = max(worst, p[1])
				}
			}
			l.Lasted, l.Oldest = figures.Say(max(l.secs, worst), "seconds"), figures.Say(worst, "seconds")
			if float64(w.To.Unix())-at[1] <= 2*w.Step.Seconds()+60 {
				l.To = "still behind at " + when(w.To, loc)
			}
			fill(&l, tenant, s.Labels["type"], s.Labels["consumer"])
			if matches(l) {
				was = append(was, l)
			}
		}
	}
	slices.SortStableFunc(was, func(a, b late) int { return cmp.Compare(b.secs, a.secs) })
	count := len(was)
	was = was[:min(count, 25)]
	found := []retrieval.Scored{}
	for _, l := range was[:min(len(was), 6)] {
		where := "" // not known while NATS is not read, or once the consumer is gone
		if l.Stream != "" {
			where = " of " + l.Stream
		}
		found = append(found, seen("Behind: "+l.Name, fmt.Sprintf("%s%s (%s), from %s to %s, the oldest message waiting %s", l.Name, where, l.Tenant, l.From, l.To, l.Oldest),
			cmp.Or(l.link, explorer(map[string]any{"expr": `max(axiom_nats_consumer_oldest_seconds{consumer=` + fmt.Sprintf("%q", l.Consumer) + `}) by (tenant)`, "logs": "", "legend": "", "unit": "seconds", "before": "", "stacked": false, "title": "Oldest message waiting for " + l.Name}, w))))
	}
	if len(found) == 0 {
		found = append(found, seen("NATS", "Nothing was behind from "+when(w.From, loc)+" to "+when(w.To, loc), page("/nats/"+window)))
	}
	content := told(w, loc)
	content["behindNow"], content["wasBehind"], content["count"] = now, was, count
	switch {
	case table.At == nil:
		content["note"] = "NATS is not being read now, so behindNow says nothing."
	default:
		content["readAt"] = when(*table.At, loc)
	}
	if r.Away != "" {
		content["away"] = r.Away
	}
	return tools.Result{Content: content, Summary: fmt.Sprintf("%d behind now, %d in the time asked about", len(now), count), Segments: found}, nil
}

type rule struct {
	ID     string `json:"_id"`
	Title  string `json:"title"`
	Advice string `json:"advice"`
	Expr   string `json:"expr"`
	Logs   string `json:"logs"`
	Unit   string `json:"unit"`
	When   string `json:"when"`
}

type alert struct {
	ID        string          `json:"_id"`
	Title     string          `json:"title"`
	Subject   string          `json:"subject"`
	Labels    json.RawMessage `json:"labels"`
	State     string          `json:"state"`
	Severity  string          `json:"severity"`
	ValueText string          `json:"valueText"`
	Detail    string          `json:"detail"`
	Rule      string          `json:"rule"`
	Since     time.Time       `json:"since"`
	OpenedAt  time.Time       `json:"openedAt"`
	ClosedAt  *time.Time      `json:"closedAt"`
	Ending    string          `json:"ending"`
	Note      string          `json:"note"`
	HeldBack  string          `json:"heldBack"`
}

func raw(v any) json.RawMessage { r, _ := json.Marshal(v); return r }

func readAs[T any](records []data.Record) []T {
	out := make([]T, 0, len(records))
	for _, r := range records {
		var v T
		if json.Unmarshal(raw(r), &v) == nil {
			out = append(out, v)
		}
	}
	return out
}

func (d Deps) alerts(call tools.Call) (tools.Result, error) {
	a, err := tools.Decode[struct {
		span
		Alert string
	}](call)
	if err != nil {
		return tools.Result{}, err
	}
	w, loc, err := d.window(call.ServiceArgs, a.span, "1d")
	if err != nil {
		return tools.Result{}, err
	}
	if d.Records == nil {
		return tools.Result{}, fmt.Errorf("no alerts are kept here")
	}
	ctx := call.Context()
	q := data.Query{Entity: alerts.EntityAlert, Limit: 40, Sort: []data.Sort{{Field: "since", Desc: true}}}
	if a.Alert != "" {
		q.Filter = &data.Filter{Field: "_id", Op: "eq", Value: raw(a.Alert)}
	} else {
		// open ones, and those that were open at some time in the window
		q.Filter = &data.Filter{Or: []data.Filter{
			{Field: "state", Op: "in", Value: raw([]string{"open", "seen"})},
			{And: []data.Filter{{Field: "since", Op: "lte", Value: raw(w.To.UTC().Format(time.RFC3339))}, {Field: "closedAt", Op: "gte", Value: raw(w.From.UTC().Format(time.RFC3339))}}},
		}}
	}
	rules := map[string]rule{}
	for _, r := range readAs[rule](d.Records(ctx, data.Query{Entity: alerts.EntityRule, Limit: 500})) {
		rules[r.ID] = r
	}
	list, found := []map[string]any{}, []retrieval.Scored{}
	open := 0
	for _, one := range readAs[alert](d.Records(ctx, q)) {
		if one.State != "closed" {
			open++
		} else if a.Alert == "" && one.Since.After(w.To) {
			continue
		}
		title := one.Title
		if one.Subject != "" {
			title += ": " + one.Subject
		}
		r := rules[one.Rule]
		o := map[string]any{"alert": one.ID, "title": title, "state": one.State, "severity": one.Severity, "value": one.ValueText, "since": when(one.Since, loc), "openedAt": when(one.OpenedAt, loc)}
		for k, v := range map[string]string{"whatToDo": r.Advice, "figure": r.Expr, "logs": r.Logs, "unit": r.Unit, "note": one.Note, "logSays": one.Detail, "heldBack": one.HeldBack} {
			if v != "" {
				o[k] = v
			}
		}
		if len(one.Labels) > 2 {
			o["labels"] = one.Labels
		}
		if one.ClosedAt != nil {
			o["closedAt"], o["ending"] = when(*one.ClosedAt, loc), one.Ending
		}
		list = append(list, o)
		if len(found) < 8 {
			found = append(found, seen("Alert: "+title, fmt.Sprintf("%s, %s, since %s. %s", one.State, one.ValueText, when(one.Since, loc), r.Advice), "workbench:monAlert/"+one.ID))
		}
	}
	if a.Alert != "" && len(list) == 0 {
		return tools.Result{}, fmt.Errorf("there is no alert %q", a.Alert)
	}
	content := told(w, loc)
	content["alerts"], content["open"] = list, open
	return tools.Result{Content: content, Summary: fmt.Sprintf("%d alerts, %d open", len(list), open), Segments: found}, nil
}

var markKinds = map[string]string{"start": "a server started", "run": "an infrastructure run", "alert": "an urgent alert began"}

func (d Deps) changes(call tools.Call) (tools.Result, error) {
	a, err := tools.Decode[struct{ span }](call)
	if err != nil {
		return tools.Result{}, err
	}
	w, loc, err := d.window(call.ServiceArgs, a.span, "1d")
	if err != nil {
		return tools.Result{}, err
	}
	ctx := call.Context()
	type change struct {
		At   string `json:"at"`
		What string `json:"what"`
		Text string `json:"text"`
		By   string `json:"by,omitempty"`
		unix int64
	}
	all, found := []change{}, []retrieval.Scored{}
	for _, m := range d.Figures.Marks(ctx, w) {
		c := change{At: unix(float64(m.At), loc), What: cmp.Or(markKinds[m.Kind], m.Kind), Text: m.Label, unix: m.At}
		all = append(all, c)
		link := m.Link
		if link == "" { // a start: the page of the parts at that time
			from := time.Unix(m.At, 0)
			near, _ := figures.Between(from.Add(-30*time.Minute), from.Add(30*time.Minute))
			link = page("/health/" + between(near))
		}
		if len(found) < 12 {
			found = append(found, seen(strings.ToUpper(c.What[:1])+c.What[1:]+": "+m.Label, c.At, link))
		}
	}
	if d.History != nil {
		h := d.History(configservice.HistoryArgs{ServiceArgs: call.ServiceArgs, From: w.From, To: w.To})
		if h.Common.Code == http.StatusOK {
			for _, c := range h.Changes {
				one := change{At: when(c.At, loc), What: "settings changed", Text: fmt.Sprintf("%s (%s): %s", cmp.Or(c.Title, c.Section), c.Scope, clip(strings.Join(c.Paths, ", "), 300)), unix: c.At.Unix()}
				if c.By != 0 && d.Person != nil {
					one.By = d.Person(ctx, c.By)
				}
				all = append(all, one)
			}
		}
	}
	slices.SortStableFunc(all, func(a, b change) int { return cmp.Compare(a.unix, b.unix) })
	content := told(w, loc)
	content["count"] = len(all)
	content["changes"] = all[max(0, len(all)-80):]
	if len(all) == 0 {
		content["note"] = "No server started, nothing ran on the infrastructure and no setting changed then."
	}
	return tools.Result{Content: content, Summary: fmt.Sprintf("%d things changed", len(all)), Segments: found}, nil
}

// checked runs a tool only for whoever may operate the deployment, asked
// again at each call.
func checked(deps func() Deps, run func(Deps, tools.Call) (tools.Result, error)) func(tools.Call) (tools.Result, error) {
	return func(call tools.Call) (tools.Result, error) {
		if !may(call.ServiceArgs) {
			return tools.Result{}, log.Code("forbidden").Errorf("you may not read the deployment's monitoring")
		}
		return run(deps(), call)
	}
}
