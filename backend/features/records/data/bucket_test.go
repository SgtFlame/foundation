package data_test

import (
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// TestBucketsCutTimesIntoPeriods (forge 48a-1): a dateTime groupBy is cut
// into days, weeks, months, quarters and years in a zone, a date into the
// same periods, each group keyed by the date its period starts on; a
// record without a time is the null group; a bucket on another field, an
// unknown unit or zone, or without groupBy is refused.
func TestBucketsCutTimesIntoPeriods(t *testing.T) {
	f := setup(t)
	f.ok("entity.create", "visit", map[string]any{"name": "Visit", "fields": []any{
		map[string]any{"name": "title", "type": "text"},
		map[string]any{"name": "at", "type": "dateTime"},
		map[string]any{"name": "day", "type": "date"},
		map[string]any{"name": "n", "type": "number"},
	}})
	f.publish("visit", 1)
	for _, v := range []map[string]any{
		{"title": "a", "at": "2026-12-07T05:00:00Z", "day": "2026-12-07", "n": 1}, // Sunday Dec 6, 23:00 in Chicago
		{"title": "b", "at": "2026-12-07T15:00:00Z", "day": "2026-12-07", "n": 2}, // Monday Dec 7 in Chicago
		{"title": "c", "at": "2026-12-31T23:30:00Z", "day": "2026-12-31", "n": 3},
		{"title": "d", "at": "2027-01-02T12:00:00Z", "day": "2027-01-02", "n": 4},
		{"title": "e", "n": 5},
	} {
		f.ok("record.create", "", map[string]any{"entity": "visit", "values": v})
	}
	f.settle()
	agg := func(field, unit, zone string) string {
		t.Helper()
		s, err := data.Summarize(args(), *f.deps, data.Aggregation{Entity: "visit", GroupBy: field, Bucket: &data.Bucket{Unit: unit, Zone: zone},
			Aggregates: []data.Aggregate{{Op: "count"}, {Op: "sum", Field: "n", As: "n"}}})
		if err != nil {
			t.Fatal(err)
		}
		return canon(s.Groups)
	}
	for _, c := range []struct{ field, unit, zone, want string }{
		{"at", "day", "", `[{"key":null,"values":{"count":1,"n":5}},{"key":"2026-12-07","values":{"count":2,"n":3}},{"key":"2026-12-31","values":{"count":1,"n":3}},{"key":"2027-01-02","values":{"count":1,"n":4}}]`},
		{"at", "day", "America/Chicago", `[{"key":null,"values":{"count":1,"n":5}},{"key":"2026-12-06","values":{"count":1,"n":1}},{"key":"2026-12-07","values":{"count":1,"n":2}},{"key":"2026-12-31","values":{"count":1,"n":3}},{"key":"2027-01-02","values":{"count":1,"n":4}}]`},
		{"at", "week", "America/Chicago", `[{"key":null,"values":{"count":1,"n":5}},{"key":"2026-11-30","values":{"count":1,"n":1}},{"key":"2026-12-07","values":{"count":1,"n":2}},{"key":"2026-12-28","values":{"count":2,"n":7}}]`},
		{"at", "month", "", `[{"key":null,"values":{"count":1,"n":5}},{"key":"2026-12-01","values":{"count":3,"n":6}},{"key":"2027-01-01","values":{"count":1,"n":4}}]`},
		{"at", "quarter", "Pacific/Auckland", `[{"key":null,"values":{"count":1,"n":5}},{"key":"2026-10-01","values":{"count":2,"n":3}},{"key":"2027-01-01","values":{"count":2,"n":7}}]`},
		{"day", "year", "", `[{"key":null,"values":{"count":1,"n":5}},{"key":"2026-01-01","values":{"count":3,"n":6}},{"key":"2027-01-01","values":{"count":1,"n":4}}]`},
	} {
		if got := agg(c.field, c.unit, c.zone); got != c.want {
			t.Errorf("%s by %s in %q:\n got %s\nwant %s", c.field, c.unit, c.zone, got, c.want)
		}
	}
	for _, q := range []data.Aggregation{
		{Entity: "visit", GroupBy: "title", Bucket: &data.Bucket{Unit: "day"}, Aggregates: []data.Aggregate{{Op: "count"}}},
		{Entity: "visit", GroupBy: "at", Bucket: &data.Bucket{Unit: "fortnight"}, Aggregates: []data.Aggregate{{Op: "count"}}},
		{Entity: "visit", GroupBy: "at", Bucket: &data.Bucket{Unit: "day", Zone: "Mars/Olympus"}, Aggregates: []data.Aggregate{{Op: "count"}}},
		{Entity: "visit", Bucket: &data.Bucket{Unit: "day"}, Aggregates: []data.Aggregate{{Op: "count"}}},
	} {
		if _, err := data.Summarize(args(), *f.deps, q); err == nil {
			t.Errorf("%+v was not refused", q)
		}
	}
	if got := data.PeriodStart(time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC), "week").Format(time.DateOnly); got != "2026-02-23" {
		t.Errorf("the week of Sunday March 1 starts %s", got)
	}
}
