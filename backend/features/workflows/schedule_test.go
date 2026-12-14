package workflows

import (
	"testing"
	"time"
)

func TestNextRun(t *testing.T) {
	at := time.Date(2026, 12, 10, 8, 7, 30, 0, time.UTC) // a Thursday
	wd := func(n float64) *float64 { return &n }
	for _, c := range []struct {
		s    Schedule
		want string
	}{
		{Schedule{Every: "minutes", N: 15}, "2026-12-10T08:15:00Z"},
		{Schedule{Every: "minutes", N: 5}, "2026-12-10T08:10:00Z"},
		{Schedule{Every: "hours", N: 2}, "2026-12-10T10:00:00Z"},
		{Schedule{Every: "daily", At: "09:30"}, "2026-12-10T09:30:00Z"},
		{Schedule{Every: "daily", At: "08:00"}, "2026-12-11T08:00:00Z"},
		{Schedule{Every: "daily", At: "09:00", Zone: "Europe/Paris"}, "2026-12-11T08:00:00Z"},
		{Schedule{Every: "weekly", At: "07:00", Weekday: wd(1)}, "2026-12-14T07:00:00Z"},
	} {
		got, err := NextRun(c.s, at)
		if err != nil || got.Format(time.RFC3339) != c.want {
			t.Errorf("%+v: got %v %v, want %s", c.s, got, err, c.want)
		}
	}
	for _, bad := range []Schedule{{Every: "minutes", N: 1}, {Every: "weekly", At: "07:00"}, {Every: "daily", At: "25:00"}, {Every: "daily", Zone: "Mars/Base"}, {Every: "yearly"}} {
		if _, err := NextRun(bad, at); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}
