package workflows

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // every process agrees on a schedule's zone
)

// Schedule is a schedule trigger's parameters (forge 50a-3).
type Schedule struct {
	Every   string   `json:"every"` // minutes, hours, daily or weekly
	N       float64  `json:"n"`
	At      string   `json:"at"` // HH:MM
	Weekday *float64 `json:"weekday"`
	Zone    string   `json:"zone"`
}

// NextRun is the first time after after that s is due, to the minute, in
// UTC; an error names what is wrong with s.
func NextRun(s Schedule, after time.Time) (time.Time, error) {
	after = after.UTC().Truncate(time.Minute)
	switch s.Every {
	case "minutes":
		n := int(s.N)
		if n == 0 {
			n = 15
		}
		if n < 5 || n > 1440 {
			return time.Time{}, fmt.Errorf("every %d minutes: choose 5 to 1440", n)
		}
		// Aligned to the hour (every 15 minutes: :00, :15, :30, :45).
		day := after.Truncate(24 * time.Hour)
		mins := int(after.Sub(day).Minutes())
		return day.Add(time.Duration((mins/n+1)*n) * time.Minute), nil
	case "hours":
		n := int(s.N)
		if n == 0 {
			n = 1
		}
		if n < 1 || n > 168 {
			return time.Time{}, fmt.Errorf("every %d hours: choose 1 to 168", n)
		}
		return after.Truncate(time.Hour).Add(time.Duration(n) * time.Hour), nil
	case "daily", "weekly":
		zone := s.Zone
		if zone == "" {
			zone = "UTC"
		}
		loc, err := time.LoadLocation(zone)
		if err != nil {
			return time.Time{}, fmt.Errorf("%q is not a time zone such as Europe/Paris", zone)
		}
		var h, m int
		at := strings.TrimSpace(s.At)
		if at == "" {
			at = "09:00"
		}
		if _, err := fmt.Sscanf(at, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
			return time.Time{}, fmt.Errorf("%q is not a time of day such as 09:30", s.At)
		}
		wd := -1
		if s.Every == "weekly" {
			if s.Weekday == nil || *s.Weekday < 0 || *s.Weekday > 6 {
				return time.Time{}, fmt.Errorf("a weekly schedule needs a weekday, 0 (Sunday) to 6")
			}
			wd = int(*s.Weekday)
		}
		local := after.In(loc)
		for i := 0; i <= 8; i++ {
			d := local.AddDate(0, 0, i)
			t := time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, loc)
			if !t.After(after) || (wd >= 0 && int(t.Weekday()) != wd) {
				continue
			}
			return t.UTC(), nil
		}
		return time.Time{}, fmt.Errorf("no time found")
	}
	return time.Time{}, fmt.Errorf("every %q: choose minutes, hours, daily or weekly", s.Every)
}
