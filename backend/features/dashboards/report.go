package dashboards

import (
	"fmt"
	"time"
)

// Schedule is when a scheduled report (dashReport, forge 48b-1b) goes out:
// daily, weekly on a weekday or monthly on a day, at an hour in a zone.
type Schedule struct {
	Frequency string `json:"frequency"`          // daily, weekly, monthly
	Weekday   string `json:"weekday,omitempty"`  // mon … sun, for weekly
	MonthDay  int    `json:"monthDay,omitempty"` // 1 to 28, for monthly
	Hour      int    `json:"hour"`               // 0 to 23
	Zone      string `json:"zone,omitempty"`     // UTC when empty
}

var weekdays = map[string]time.Weekday{"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday, "thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday}

// Check says what is wrong with a schedule, or nothing.
func (s Schedule) Check() string {
	switch s.Frequency {
	case "daily":
	case "weekly":
		if _, ok := weekdays[s.Weekday]; !ok {
			return "a weekly report names a weekday (mon to sun), not " + fmt.Sprintf("%q", s.Weekday)
		}
	case "monthly":
		if s.MonthDay < 1 || s.MonthDay > 28 {
			return "a monthly report goes out on day 1 to 28"
		}
	default:
		return "a report goes out daily, weekly or monthly, not " + fmt.Sprintf("%q", s.Frequency)
	}
	if s.Hour < 0 || s.Hour > 23 {
		return "the hour is 0 to 23"
	}
	if s.Zone != "" {
		if _, err := time.LoadLocation(s.Zone); err != nil {
			return "there is no time zone " + s.Zone
		}
	}
	return ""
}

// Next is the first time after after the report goes out: at, its period
// (the local date, yyyymmdd, naming that send) and a label for a subject
// line (Monday 14 December 2026).
func (s Schedule) Next(after time.Time) (at time.Time, period, label string, err error) {
	if p := s.Check(); p != "" {
		return time.Time{}, "", "", fmt.Errorf("%s", p)
	}
	loc := time.UTC
	if s.Zone != "" {
		loc, _ = time.LoadLocation(s.Zone)
	}
	local := after.In(loc)
	y, m, d := local.Date()
	for i := 0; i < 400; i++ {
		day := time.Date(y, m, d+i, 0, 0, 0, 0, loc)
		switch s.Frequency {
		case "weekly":
			if day.Weekday() != weekdays[s.Weekday] {
				continue
			}
		case "monthly":
			if day.Day() != s.MonthDay {
				continue
			}
		}
		at = time.Date(day.Year(), day.Month(), day.Day(), s.Hour, 0, 0, 0, loc)
		if at.After(after) {
			return at.UTC(), day.Format("20060102"), day.Format("Monday 2 January 2006"), nil
		}
	}
	return time.Time{}, "", "", fmt.Errorf("the schedule never comes")
}
