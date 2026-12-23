// Package dashboards is the dashboards' query spec (forge 48a-1): what a
// widget reads, checked against its entity type, and the aggregation it
// becomes with its dashboard's filters (a date range and a person), so the
// widget's live query, the dashboards.query tool and a scheduled report
// read the same thing. The library app itself is dashboards/app.
package dashboards

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

var log = logging.In("dashboards")

// Spec is a widget's query (48's query spec): records.aggregate's request
// plus the fields the dashboard's filters apply to. Never free SQL.
type Spec struct {
	Entity   string                     `json:"entity"`
	Where    map[string]json.RawMessage `json:"where,omitempty"`
	Filter   *data.Filter               `json:"filter,omitempty"`
	GroupBy  string                     `json:"groupBy,omitempty"`
	Bucket   *data.Bucket               `json:"bucket,omitempty"`
	Measures []data.Aggregate           `json:"measures,omitempty"`
	// DateField is the date or dateTime field the dashboard's date range
	// applies to; the range is ignored without one.
	DateField string `json:"dateField,omitempty"`
	// OwnerField is the user relation field the dashboard's person applies
	// to; the person is ignored without one.
	OwnerField string `json:"ownerField,omitempty"`
	// Format and Currency only say how the numbers are shown (mui.chart's
	// and mui.metric's format: number, money, percent, duration); the
	// query ignores them (forge 48a-2).
	Format   string `json:"format,omitempty"`
	Currency string `json:"currency,omitempty"`
	// Figures, in place of an entity type and its fields, asks what the
	// deployment measured (forge 72c-2): a widget of kind metric.
	Figures *Figures `json:"figures,omitempty"`
}

// Filters are a dashboard's filters, as its record holds them.
type Filters struct {
	Range  string `json:"range,omitempty"`
	Person string `json:"person,omitempty"`
	Zone   string `json:"zone,omitempty"`
}

// Ranges are the date ranges a dashboard may follow.
var Ranges = []string{"all", "last7", "last30", "thisMonth", "lastMonth", "thisQuarter", "thisYear"}

// Range is the period a named range covers at now, in loc: from (included)
// to to (excluded), and when it next moves (the next midnight in loc). ok
// is false for all, or an unknown range.
func Range(name string, now time.Time, loc *time.Location) (from, to, next time.Time, ok bool) {
	now = now.In(loc)
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, loc)
	next = today.AddDate(0, 0, 1)
	switch name {
	case "last7":
		return today.AddDate(0, 0, -6), next, next, true
	case "last30":
		return today.AddDate(0, 0, -29), next, next, true
	case "thisMonth":
		s := data.PeriodStart(now, "month")
		return s, s.AddDate(0, 1, 0), next, true
	case "lastMonth":
		s := data.PeriodStart(now, "month")
		return s.AddDate(0, -1, 0), s, next, true
	case "thisQuarter":
		s := data.PeriodStart(now, "quarter")
		return s, s.AddDate(0, 3, 0), next, true
	case "thisYear":
		s := data.PeriodStart(now, "year")
		return s, s.AddDate(1, 0, 0), next, true
	}
	return time.Time{}, time.Time{}, time.Time{}, false
}

// Request is the aggregation a widget's spec reads with its dashboard's
// filters at now, checked against the entity type as args sees it: the
// range ANDed on DateField (dates for a date field, UTC times for a
// dateTime), the person on OwnerField, and a count when no measure is
// given. next is when the range moves (zero when it never does).
func Request(args features.ServiceArgs, d data.Deps, s Spec, f Filters, now time.Time) (q data.Aggregation, next time.Time, err error) {
	bad := func(format string, a ...any) (data.Aggregation, time.Time, error) {
		return q, next, log.Code("bad_spec").Errorf(format, a...)
	}
	if strings.TrimSpace(s.Entity) == "" {
		return bad("name the entity type the widget reads")
	}
	e, problems := data.Entity(args, d.Projections, s.Entity)
	if problems != nil {
		return bad("%s", problems[0].Message)
	}
	field := func(id, what string, types ...string) (records.Field, error) {
		fl, ok := fieldOf(e, id)
		if !ok {
			return fl, log.Code("bad_spec").Errorf("%s has no field %q (%s)", e.Name, id, what)
		}
		if len(types) > 0 && !slices.Contains(types, fl.Type) {
			return fl, log.Code("bad_spec").Errorf("%s's %s is a %s field; the %s must be a %s field", e.Name, fl.Name, fl.Type, what, strings.Join(types, " or "))
		}
		return fl, nil
	}
	q = data.Aggregation{Entity: s.Entity, Where: s.Where, GroupBy: s.GroupBy, Bucket: s.Bucket, Aggregates: s.Measures}
	if len(q.Aggregates) == 0 {
		q.Aggregates = []data.Aggregate{{Op: "count"}}
	}
	if q.Bucket != nil && q.Bucket.Zone == "" {
		b := *q.Bucket
		b.Zone = f.Zone
		q.Bucket = &b
	}
	var and []data.Filter
	if s.Filter != nil {
		and = append(and, *s.Filter)
	}
	loc := time.UTC
	if f.Zone != "" {
		l, err := time.LoadLocation(f.Zone)
		if err != nil {
			return bad("there is no time zone %q", f.Zone)
		}
		loc = l
	}
	if f.Range != "" && !slices.Contains(Ranges, f.Range) {
		return bad("there is no date range %q; use one of %s", f.Range, strings.Join(Ranges, ", "))
	}
	if s.DateField != "" {
		fl, err := field(s.DateField, "the date range's field", "date", "dateTime")
		if err != nil {
			return q, next, err
		}
		if from, to, n, ok := Range(f.Range, now, loc); ok {
			next = n
			v := func(t time.Time) json.RawMessage {
				if fl.Type == "date" {
					b, _ := json.Marshal(t.Format(time.DateOnly))
					return b
				}
				b, _ := json.Marshal(t.UTC().Format(time.RFC3339))
				return b
			}
			and = append(and, data.Filter{Field: fl.ID, Op: "gte", Value: v(from)}, data.Filter{Field: fl.ID, Op: "lt", Value: v(to)})
		}
	}
	if s.OwnerField != "" {
		fl, err := field(s.OwnerField, "the person's field", "relation", "user")
		if err != nil {
			return q, next, err
		}
		if f.Person != "" {
			b, _ := json.Marshal(f.Person)
			and = append(and, data.Filter{Field: fl.ID, Op: "eq", Value: b})
		}
	}
	switch len(and) {
	case 0:
	case 1:
		q.Filter = &and[0]
	default:
		q.Filter = &data.Filter{And: and}
	}
	return q, next, nil
}

// BucketLabels names a time bucket's keys (its first day) as a person reads
// them: Dec 2026, Q1 2027, 2027, the week of Dec 7, Dec 7 2026. A key that
// is not a date is left out.
func BucketLabels(unit string, groups []data.Group) map[string]string {
	out := map[string]string{}
	for _, g := range groups {
		var s string
		if json.Unmarshal(g.Key, &s) != nil || len(s) < 10 {
			continue
		}
		t, err := time.Parse("2006-01-02", s[:10])
		if err != nil {
			continue
		}
		switch unit {
		case "year":
			out[string(g.Key)] = t.Format("2006")
		case "quarter":
			out[string(g.Key)] = fmt.Sprintf("Q%d %d", (int(t.Month())-1)/3+1, t.Year())
		case "month":
			out[string(g.Key)] = t.Format("Jan 2006")
		case "week":
			out[string(g.Key)] = "Week of " + t.Format("Jan 2")
		default:
			out[string(g.Key)] = t.Format("Jan 2 2006")
		}
	}
	return out
}

// Labels names a relation groupBy's keys (forge 48a-1): the related
// records' titles as args may read them, or a user's display name; other
// keys, and those not found, are left out, so a chart shows them as they
// are.
func Labels(args features.ServiceArgs, d data.Deps, q data.Aggregation, groups []data.Group) map[string]string {
	out := map[string]string{}
	if q.GroupBy != "" && q.Bucket != nil {
		return BucketLabels(q.Bucket.Unit, groups)
	}
	if q.GroupBy == "" {
		return out
	}
	e, problems := data.Entity(args, d.Projections, q.Entity)
	if problems != nil {
		return out
	}
	f, _, ok := e.FieldByID(q.GroupBy)
	if !ok {
		return out
	}
	rel := ""
	switch {
	case f.Type == "user":
		rel = records.UserEntity
	case f.Type == "relation" && f.Relation != nil:
		rel = f.Relation.Entity
	case f.Type == "enum":
		for _, o := range f.Options {
			b, _ := json.Marshal(o.ID)
			out[string(b)] = o.Name
		}
		return out
	default:
		return out
	}
	var ids []string
	keyOf := map[string]string{} // id → the group's key JSON
	for _, g := range groups {
		var s string
		if json.Unmarshal(g.Key, &s) != nil {
			var n json.Number
			if json.Unmarshal(g.Key, &n) != nil {
				continue
			}
			s = n.String()
		}
		if s != "" {
			ids = append(ids, s)
			keyOf[s] = string(g.Key)
		}
	}
	if len(ids) == 0 {
		return out
	}
	if rel == records.UserEntity {
		if d.Users == nil {
			return out
		}
		var nums []uint64
		for _, id := range ids {
			if n, err := strconv.ParseUint(id, 10, 64); err == nil {
				nums = append(nums, n)
			}
		}
		for n, u := range d.Users(args.Principal.TenantID, nums) {
			name := u.DisplayName
			if name == "" {
				name = u.Username
			}
			out[keyOf[strconv.FormatUint(n, 10)]] = name
		}
		return out
	}
	re, problems := data.Entity(args, d.Projections, rel)
	if problems != nil {
		return out
	}
	vals, _ := json.Marshal(ids)
	res, err := data.Find(args, d, data.Query{Entity: rel, Filter: &data.Filter{Field: "_id", Op: "in", Value: vals}, Limit: len(ids)})
	if err != nil {
		return out
	}
	for _, r := range res.Records {
		var id string
		_ = json.Unmarshal(r["_id"], &id)
		if k, ok := keyOf[id]; ok {
			out[k] = records.TitleOf(re, r)
		}
	}
	return out
}

// Drill is the query for the records behind one group of a widget (forge
// 48b-2a): the widget's request with its dashboard's filters, narrowed to
// the records whose groupBy value is key (key the group's key as Read
// widget gives it: a value, an item of a list-like field, the date a
// bucket starts on, or null for none). Without a groupBy every record the
// widget counts is behind its one group. limit caps the page (100 when 0).
func Drill(args features.ServiceArgs, d data.Deps, s Spec, f Filters, now time.Time, key json.RawMessage, limit int) (data.Query, error) {
	agg, _, err := Request(args, d, s, f, now)
	if err != nil {
		return data.Query{}, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := data.Query{Entity: agg.Entity, Where: agg.Where, Limit: limit, Sort: []data.Sort{{Field: "_updatedAt", Desc: true}}}
	var and []data.Filter
	if agg.Filter != nil {
		and = append(and, *agg.Filter)
	}
	if s.GroupBy != "" {
		e, problems := data.Entity(args, d.Projections, s.Entity)
		if problems != nil {
			return q, log.Code("bad_spec").Errorf("%s", problems[0].Message)
		}
		fl, ok := fieldOf(e, s.GroupBy)
		if !ok {
			return q, log.Code("bad_spec").Errorf("%s has no field %q to group by", e.Name, s.GroupBy)
		}
		if len(key) == 0 {
			key = json.RawMessage("null")
		}
		switch _, many := records.ItemOf(fl); {
		case records.IsNull(key):
			and = append(and, data.Filter{Field: fl.ID, Op: "eq", Value: json.RawMessage("null")})
		case agg.Bucket != nil:
			var day string
			if json.Unmarshal(key, &day) != nil {
				return q, log.Code("bad_key").Errorf("a period's key is the date it starts on")
			}
			loc := time.UTC
			if agg.Bucket.Zone != "" {
				if l, err := time.LoadLocation(agg.Bucket.Zone); err == nil {
					loc = l
				}
			}
			start, err := time.ParseInLocation(time.DateOnly, day, loc)
			if err != nil {
				return q, log.Code("bad_key").Errorf("a period's key is the date it starts on, not %q", day)
			}
			end := periodEnd(start, agg.Bucket.Unit)
			v := func(t time.Time) json.RawMessage {
				if fl.Type == "date" {
					b, _ := json.Marshal(t.Format(time.DateOnly))
					return b
				}
				b, _ := json.Marshal(t.UTC().Format(time.RFC3339))
				return b
			}
			and = append(and, data.Filter{Field: fl.ID, Op: "gte", Value: v(start)}, data.Filter{Field: fl.ID, Op: "lt", Value: v(end)})
		case many:
			and = append(and, data.Filter{Field: fl.ID, Op: "contains", Value: key})
		default:
			and = append(and, data.Filter{Field: fl.ID, Op: "eq", Value: key})
		}
	}
	switch len(and) {
	case 0:
	case 1:
		q.Filter = &and[0]
	default:
		q.Filter = &data.Filter{And: and}
	}
	return q, nil
}

// periodEnd is when the period of unit starting at start ends.
func periodEnd(start time.Time, unit string) time.Time {
	switch unit {
	case "week":
		return start.AddDate(0, 0, 7)
	case "month":
		return start.AddDate(0, 1, 0)
	case "quarter":
		return start.AddDate(0, 3, 0)
	case "year":
		return start.AddDate(1, 0, 0)
	}
	return start.AddDate(0, 0, 1)
}

// fieldOf is a visible field of a widget's type, or the record's own
// _createdAt or _updatedAt (forge 62j-1: contacts by when they came in).
func fieldOf(e records.EntityType, id string) (records.Field, bool) {
	if id == data.MetaCreatedAt || id == data.MetaUpdatedAt {
		return data.MetaField(id)
	}
	fl, _, ok := e.FieldByID(id)
	return fl, ok && !fl.Hidden
}
