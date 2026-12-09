package dashboards

import (
	"testing"
	"time"
)

func TestScheduleNext(t *testing.T) {
	after := time.Date(2026, 12, 9, 15, 30, 0, 0, time.UTC) // a Wednesday
	for _, c := range []struct {
		s      Schedule
		at     string
		period string
	}{
		{Schedule{Frequency: "daily", Hour: 8, Zone: "America/Chicago"}, "2026-12-10T14:00:00Z", "20261210"},
		{Schedule{Frequency: "daily", Hour: 16}, "2026-12-09T16:00:00Z", "20261209"},
		{Schedule{Frequency: "weekly", Weekday: "mon", Hour: 9}, "2026-12-14T09:00:00Z", "20261214"},
		{Schedule{Frequency: "weekly", Weekday: "wed", Hour: 15}, "2026-12-16T15:00:00Z", "20261216"},
		{Schedule{Frequency: "monthly", MonthDay: 1, Hour: 7, Zone: "Europe/London"}, "2027-01-01T07:00:00Z", "20270101"},
	} {
		at, period, label, err := c.s.Next(after)
		if err != nil || at.Format(time.RFC3339) != c.at || period != c.period || label == "" {
			t.Errorf("%+v: %v %s %s %v", c.s, at, period, label, err)
		}
	}
	for _, bad := range []Schedule{{Frequency: "hourly"}, {Frequency: "weekly", Weekday: "x"}, {Frequency: "monthly", MonthDay: 31}, {Frequency: "daily", Hour: 24}, {Frequency: "daily", Zone: "Nowhere/Here"}} {
		if bad.Check() == "" {
			t.Errorf("%+v passes", bad)
		}
	}
}
