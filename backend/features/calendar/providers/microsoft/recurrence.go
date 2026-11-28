package microsoft

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/calendar/when"
)

// Graph keeps a series' rule as a patternedRecurrence, not an RRULE:
// these convert between the two for the rules Graph can hold (daily,
// weekly, monthly and yearly by day of the month or by the nth weekday,
// ending never, after a count or on a date) and refuse the rest by name.

// Pattern is a recurrencePattern.
type Pattern struct {
	Type           string   `json:"type"` // daily, weekly, absoluteMonthly, relativeMonthly, absoluteYearly, relativeYearly
	Interval       int      `json:"interval"`
	Month          int      `json:"month,omitempty"`
	DayOfMonth     int      `json:"dayOfMonth,omitempty"`
	DaysOfWeek     []string `json:"daysOfWeek,omitempty"` // sunday … saturday
	FirstDayOfWeek string   `json:"firstDayOfWeek,omitempty"`
	Index          string   `json:"index,omitempty"` // first, second, third, fourth, last
}

// Range is a recurrenceRange.
type Range struct {
	Type                string `json:"type"` // endDate, noEnd, numbered
	StartDate           string `json:"startDate"`
	EndDate             string `json:"endDate,omitempty"`
	RecurrenceTimeZone  string `json:"recurrenceTimeZone,omitempty"`
	NumberOfOccurrences int    `json:"numberOfOccurrences,omitempty"`
}

// Recurrence is a patternedRecurrence.
type Recurrence struct {
	Pattern Pattern `json:"pattern"`
	Range   Range   `json:"range"`
}

var days = []struct{ rfc, graph string }{
	{"SU", "sunday"}, {"MO", "monday"}, {"TU", "tuesday"}, {"WE", "wednesday"}, {"TH", "thursday"}, {"FR", "friday"}, {"SA", "saturday"},
}

func dayGraph(rfc string) (string, bool) {
	for _, d := range days {
		if d.rfc == rfc {
			return d.graph, true
		}
	}
	return "", false
}

func dayRFC(graph string) (string, bool) {
	for _, d := range days {
		if strings.EqualFold(d.graph, graph) {
			return d.rfc, true
		}
	}
	return "", false
}

var indexes = map[int]string{1: "first", 2: "second", 3: "third", 4: "fourth", -1: "last"}

func indexNumber(s string) (int, bool) {
	for n, name := range indexes {
		if strings.EqualFold(name, s) {
			return n, true
		}
	}
	return 0, false
}

// ToPattern converts an RRULE for a series starting at start (zone the
// series' Windows or IANA zone, written as recurrenceTimeZone) into
// Graph's shape.
func ToPattern(rrule string, start when.Zoned, zone string) (Recurrence, error) {
	parts := map[string]string{}
	for _, p := range strings.Split(strings.TrimPrefix(strings.TrimSpace(rrule), "RRULE:"), ";") {
		if p == "" {
			continue
		}
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			return Recurrence{}, fmt.Errorf("the rule part %q is not NAME=value", p)
		}
		parts[strings.ToUpper(k)] = strings.ToUpper(v)
	}
	first, err := startLocal(start)
	if err != nil {
		return Recurrence{}, err
	}
	r := Recurrence{Pattern: Pattern{Interval: 1}, Range: Range{Type: "noEnd", StartDate: first.Format(when.DateLayout), RecurrenceTimeZone: zone}}
	for k, v := range parts {
		switch k {
		case "FREQ", "BYDAY", "BYMONTHDAY", "BYMONTH", "BYSETPOS", "COUNT", "UNTIL", "WKST":
		case "INTERVAL":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return Recurrence{}, fmt.Errorf("INTERVAL=%s is not a positive number", v)
			}
			r.Pattern.Interval = n
		default:
			return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep a rule with %s", k)
		}
	}
	// BYDAY as weekdays, with any nth prefix taken out.
	var byday []string
	nth := 0
	if v := parts["BYDAY"]; v != "" {
		for _, d := range strings.Split(v, ",") {
			i := strings.IndexFunc(d, func(r rune) bool { return r >= 'A' && r <= 'Z' })
			if i < 0 {
				return Recurrence{}, fmt.Errorf("BYDAY=%s is not a weekday", d)
			}
			if i > 0 {
				n, err := strconv.Atoi(d[:i])
				if err != nil || (nth != 0 && n != nth) {
					return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep BYDAY=%s", v)
				}
				nth = n
			}
			g, ok := dayGraph(d[i:])
			if !ok {
				return Recurrence{}, fmt.Errorf("BYDAY=%s is not a weekday", d)
			}
			byday = append(byday, g)
		}
	}
	if v := parts["BYSETPOS"]; v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || nth != 0 {
			return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep BYSETPOS=%s", v)
		}
		nth = n
	}
	if nth != 0 {
		idx, ok := indexes[nth]
		if !ok {
			return Recurrence{}, fmt.Errorf("Microsoft Graph keeps only the first to fourth or the last weekday, not %d", nth)
		}
		r.Pattern.Index = idx
	}
	single := func(name string, def int) (int, error) {
		v := parts[name]
		if v == "" {
			return def, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || strings.Contains(v, ",") {
			return 0, fmt.Errorf("Microsoft Graph keeps one %s, not %s", name, v)
		}
		return n, nil
	}
	wkst := ""
	if v := parts["WKST"]; v != "" {
		if wkst, _ = dayGraph(v); wkst == "" {
			return Recurrence{}, fmt.Errorf("WKST=%s is not a weekday", v)
		}
	}
	switch parts["FREQ"] {
	case "DAILY":
		if parts["BYMONTHDAY"] != "" || parts["BYMONTH"] != "" || nth != 0 {
			return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep that daily rule")
		}
		if len(byday) > 0 { // every listed weekday
			if r.Pattern.Interval != 1 {
				return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep a daily rule on weekdays every %d days", r.Pattern.Interval)
			}
			r.Pattern.Type, r.Pattern.DaysOfWeek, r.Pattern.FirstDayOfWeek = "weekly", byday, orDefault(wkst, "monday")
		} else {
			r.Pattern.Type = "daily"
		}
	case "WEEKLY":
		if parts["BYMONTHDAY"] != "" || parts["BYMONTH"] != "" || nth != 0 {
			return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep that weekly rule")
		}
		if len(byday) == 0 {
			g, _ := dayGraph(rfcDay(first.Weekday()))
			byday = []string{g}
		}
		r.Pattern.Type, r.Pattern.DaysOfWeek, r.Pattern.FirstDayOfWeek = "weekly", byday, orDefault(wkst, "monday")
	case "MONTHLY", "YEARLY":
		yearly := parts["FREQ"] == "YEARLY"
		if yearly {
			m, err := single("BYMONTH", int(first.Month()))
			if err != nil {
				return Recurrence{}, err
			}
			r.Pattern.Month = m
		} else if parts["BYMONTH"] != "" {
			return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep a monthly rule limited to some months")
		}
		switch {
		case len(byday) > 0:
			if nth == 0 || parts["BYMONTHDAY"] != "" {
				return Recurrence{}, fmt.Errorf("Microsoft Graph keeps a monthly or yearly rule by weekday only with which one (first to fourth, or last)")
			}
			r.Pattern.Type, r.Pattern.DaysOfWeek = "relativeMonthly", byday
			if yearly {
				r.Pattern.Type = "relativeYearly"
			}
		default:
			if nth != 0 {
				return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep BYSETPOS without BYDAY")
			}
			d, err := single("BYMONTHDAY", first.Day())
			if err != nil {
				return Recurrence{}, err
			}
			if d < 1 || d > 31 {
				return Recurrence{}, fmt.Errorf("Microsoft Graph keeps a day of the month from 1 to 31, not %d", d)
			}
			r.Pattern.Type, r.Pattern.DayOfMonth = "absoluteMonthly", d
			if yearly {
				r.Pattern.Type = "absoluteYearly"
			}
		}
	default:
		return Recurrence{}, fmt.Errorf("Microsoft Graph cannot keep a rule with FREQ=%s", parts["FREQ"])
	}
	switch {
	case parts["COUNT"] != "" && parts["UNTIL"] != "":
		return Recurrence{}, fmt.Errorf("a rule has COUNT or UNTIL, not both")
	case parts["COUNT"] != "":
		n, err := strconv.Atoi(parts["COUNT"])
		if err != nil || n < 1 {
			return Recurrence{}, fmt.Errorf("COUNT=%s is not a positive number", parts["COUNT"])
		}
		r.Range.Type, r.Range.NumberOfOccurrences = "numbered", n
	case parts["UNTIL"] != "":
		d, err := untilDate(parts["UNTIL"], start.Zone)
		if err != nil {
			return Recurrence{}, err
		}
		r.Range.Type, r.Range.EndDate = "endDate", d
	}
	return r, nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func rfcDay(d time.Weekday) string { return days[int(d)].rfc }

// startLocal is a series' first start as a local date and time.
func startLocal(start when.Zoned) (time.Time, error) {
	if start.Date != "" {
		return time.Parse(when.DateLayout, start.Date)
	}
	return when.ParseLocal(start.Local)
}

// untilDate is UNTIL's local date in the series' zone (Graph's endDate is
// a date: the last day an occurrence may start).
func untilDate(v, zone string) (string, error) {
	switch {
	case len(v) == 8:
		t, err := time.Parse("20060102", v)
		if err != nil {
			return "", fmt.Errorf("UNTIL=%s is not a date", v)
		}
		return t.Format(when.DateLayout), nil
	case strings.HasSuffix(v, "Z"):
		t, err := time.Parse("20060102T150405Z", v)
		if err != nil {
			return "", fmt.Errorf("UNTIL=%s is not a time", v)
		}
		loc, err := when.Location(zone)
		if err != nil {
			loc = time.UTC
		}
		return t.In(loc).Format(when.DateLayout), nil
	default:
		t, err := time.Parse("20060102T150405", v)
		if err != nil {
			return "", fmt.Errorf("UNTIL=%s is not a time", v)
		}
		return t.Format(when.DateLayout), nil
	}
}

// FromPattern converts Graph's recurrence back into an RRULE for a series
// starting at start (its zone the one the end date is read in).
func FromPattern(r Recurrence, start when.Zoned) (string, error) {
	p := r.Pattern
	var out []string
	add := func(s string) { out = append(out, s) }
	weekdays := func() (string, error) {
		var ds []string
		for _, d := range p.DaysOfWeek {
			rfc, ok := dayRFC(d)
			if !ok {
				return "", fmt.Errorf("%q is not a weekday", d)
			}
			ds = append(ds, rfc)
		}
		sort.SliceStable(ds, func(i, j int) bool { return weekdayIndex(ds[i]) < weekdayIndex(ds[j]) })
		return strings.Join(ds, ","), nil
	}
	switch p.Type {
	case "daily":
		add("FREQ=DAILY")
	case "weekly":
		add("FREQ=WEEKLY")
	case "absoluteMonthly", "relativeMonthly":
		add("FREQ=MONTHLY")
	case "absoluteYearly", "relativeYearly":
		add("FREQ=YEARLY")
	default:
		return "", fmt.Errorf("the recurrence type %q is not known", p.Type)
	}
	if p.Interval > 1 {
		add("INTERVAL=" + strconv.Itoa(p.Interval))
	}
	switch p.Type {
	case "weekly":
		ds, err := weekdays()
		if err != nil {
			return "", err
		}
		if ds != "" {
			add("BYDAY=" + ds)
		}
		if p.Interval > 1 && p.FirstDayOfWeek != "" {
			if w, ok := dayRFC(p.FirstDayOfWeek); ok {
				add("WKST=" + w)
			}
		}
	case "absoluteMonthly":
		add("BYMONTHDAY=" + strconv.Itoa(p.DayOfMonth))
	case "absoluteYearly":
		add("BYMONTH=" + strconv.Itoa(p.Month))
		add("BYMONTHDAY=" + strconv.Itoa(p.DayOfMonth))
	case "relativeMonthly", "relativeYearly":
		if p.Type == "relativeYearly" {
			add("BYMONTH=" + strconv.Itoa(p.Month))
		}
		ds, err := weekdays()
		if err != nil {
			return "", err
		}
		n, ok := indexNumber(orDefault(p.Index, "first"))
		if !ok {
			return "", fmt.Errorf("the index %q is not known", p.Index)
		}
		add("BYDAY=" + ds)
		add("BYSETPOS=" + strconv.Itoa(n))
	}
	switch r.Range.Type {
	case "numbered":
		add("COUNT=" + strconv.Itoa(r.Range.NumberOfOccurrences))
	case "endDate":
		d, err := time.Parse(when.DateLayout, r.Range.EndDate)
		if err != nil {
			return "", fmt.Errorf("the end date %q is not a date", r.Range.EndDate)
		}
		if start.Date != "" {
			add("UNTIL=" + d.Format("20060102"))
			break
		}
		zone := start.Zone
		if z := r.Range.RecurrenceTimeZone; z != "" {
			if iana, ok := when.IANA(z); ok {
				zone = iana
			}
		}
		loc, err := when.Location(zone)
		if err != nil {
			loc = time.UTC
		}
		last := when.Instant(d.Add(24*time.Hour-time.Second), loc)
		add("UNTIL=" + last.UTC().Format("20060102T150405Z"))
	}
	return strings.Join(out, ";"), nil
}

func weekdayIndex(rfc string) int {
	for i, d := range days {
		if d.rfc == rfc {
			return (i + 6) % 7 // Monday first
		}
	}
	return 7
}
