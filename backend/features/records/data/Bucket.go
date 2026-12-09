package data

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // every process agrees on the zones a bucket is cut in

	"github.com/SgtFlame/foundation/backend/features/records"
)

// Bucket cuts a date or dateTime groupBy into periods (forge 48a-1): each
// group is one period, keyed by the date it starts on (YYYY-MM-DD) in Zone,
// so a line chart over time stays live on the server.
type Bucket struct {
	// Unit is day, week (starting Monday), month, quarter or year.
	Unit string `json:"unit"`
	// Zone is the IANA zone a dateTime is cut in; UTC when empty. A date
	// field's values are already days and ignore it.
	Zone string `json:"zone,omitempty"`
}

// BucketUnits are a bucket's units.
var BucketUnits = []string{"day", "week", "month", "quarter", "year"}

type bucketer struct {
	unit string
	loc  *time.Location
	date bool // the field is a date, not a dateTime
}

func newBucketer(b *Bucket, f records.Field) (*bucketer, error) {
	if f.Type != "date" && f.Type != "dateTime" {
		return nil, log.Code("bad_aggregate").Errorf("%s is a %s field: only a date or dateTime field is cut into periods", f.Name, f.Type)
	}
	if !slices.Contains(BucketUnits, b.Unit) {
		return nil, log.Code("bad_aggregate").Errorf("there is no period %q; use one of %s", b.Unit, strings.Join(BucketUnits, ", "))
	}
	loc := time.UTC
	if b.Zone != "" {
		l, err := time.LoadLocation(b.Zone)
		if err != nil {
			return nil, log.Code("bad_aggregate").Errorf("there is no time zone %q", b.Zone)
		}
		loc = l
	}
	return &bucketer{unit: b.Unit, loc: loc, date: f.Type == "date"}, nil
}

// key is the period a value falls in, as the date it starts on; null for
// none or a value that is not a time.
func (b *bucketer) key(v json.RawMessage) (json.RawMessage, string) {
	var s string
	if records.IsNull(v) || json.Unmarshal(v, &s) != nil {
		return json.RawMessage("null"), records.NullToken
	}
	var t time.Time
	var err error
	if b.date {
		t, err = time.Parse(time.DateOnly, s)
	} else {
		t, err = time.Parse(time.RFC3339Nano, s)
		t = t.In(b.loc)
	}
	if err != nil {
		return json.RawMessage("null"), records.NullToken
	}
	start := PeriodStart(t, b.unit)
	day := start.Format(time.DateOnly)
	return raw(day), day
}

// PeriodStart is the first day of the period of unit holding t, in t's zone.
func PeriodStart(t time.Time, unit string) time.Time {
	y, m, d := t.Date()
	switch unit {
	case "week":
		wd := (int(t.Weekday()) + 6) % 7 // Monday is 0
		return time.Date(y, m, d-wd, 0, 0, 0, 0, t.Location())
	case "month":
		return time.Date(y, m, 1, 0, 0, 0, 0, t.Location())
	case "quarter":
		return time.Date(y, m-(m-1)%3, 1, 0, 0, 0, 0, t.Location())
	case "year":
		return time.Date(y, 1, 1, 0, 0, 0, 0, t.Location())
	}
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}
