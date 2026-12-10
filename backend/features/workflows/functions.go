package workflows

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Function is one workflow function, described for the field mapper and a
// model.
type Function struct {
	Name        string `json:"name"`
	Signature   string `json:"signature"`
	Description string `json:"description"`
	Example     string `json:"example"`
}

// Functions are the functions workflow expressions add to the expression
// language's own (upper, lower, trim, split, join, len, filter, map, …).
var Functions = []Function{
	{"addDays", "addDays(date, n)", "The date n days after date (before it when n is negative), as yyyy-mm-dd; date is an RFC 3339 time or a yyyy-mm-dd date", `addDays($today, 7)`},
	{"addHours", "addHours(time, n)", "The time n hours after time, RFC 3339 UTC", `addHours($now, 2)`},
	{"formatDate", "formatDate(date, layout)", "A date written with a layout of YYYY, MM, DD, HH, mm and ss, or the month and weekday names MMMM and dddd", `formatDate($now, "dddd D MMMM YYYY")`},
	{"slug", "slug(text)", "The text in lower case with every run of other characters as one -", `slug($json.company)`},
	{"firstName", "firstName(name)", "The first word of a person's name", `firstName($json.name)`},
	{"pluck", "pluck(list, field)", "Each item's field, from a list of objects", `pluck($json.lines, "sku")`},
	{"default", "default(value, fallback)", "fallback when value is missing or empty text", `default($json.phone, "none")`},
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func functions(now time.Time) map[string]any {
	return map[string]any{
		"addDays": func(d any, n any) (string, error) {
			t, err := parseTime(d, now)
			if err != nil {
				return "", err
			}
			return t.AddDate(0, 0, int(number(n))).Format("2006-01-02"), nil
		},
		"addHours": func(d any, n any) (string, error) {
			t, err := parseTime(d, now)
			if err != nil {
				return "", err
			}
			return t.Add(time.Duration(number(n) * float64(time.Hour))).UTC().Format(time.RFC3339), nil
		},
		"formatDate": func(d any, layout string) (string, error) {
			t, err := parseTime(d, now)
			if err != nil {
				return "", err
			}
			return t.Format(goLayout(layout)), nil
		},
		"slug": func(s any) string {
			return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(fmt.Sprint(orEmpty(s))), "-"), "-")
		},
		"firstName": func(s any) string {
			f := strings.Fields(fmt.Sprint(orEmpty(s)))
			if len(f) == 0 {
				return ""
			}
			return f[0]
		},
		"pluck": func(list any, field string) []any {
			items, _ := list.([]any)
			out := make([]any, 0, len(items))
			for _, it := range items {
				if m, ok := it.(map[string]any); ok {
					out = append(out, m[field])
				}
			}
			return out
		},
		"default": func(v any, fallback any) any {
			if v == nil || v == "" {
				return fallback
			}
			return v
		},
	}
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func number(v any) float64 {
	switch t := v.(type) {
	case int:
		return float64(t)
	case int64:
		return float64(t)
	case float64:
		return t
	}
	return 0
}

func parseTime(v any, now time.Time) (time.Time, error) {
	switch t := v.(type) {
	case nil:
		return now.UTC(), nil
	case time.Time:
		return t, nil
	case string:
		for _, l := range []string{time.RFC3339Nano, "2006-01-02T15:04", "2006-01-02"} {
			if p, err := time.Parse(l, t); err == nil {
				return p, nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("%v is not a date", v)
}

// goLayout turns YYYY-MM-DD HH:mm:ss and the names MMMM and dddd into a Go
// layout.
func goLayout(l string) string {
	r := strings.NewReplacer("YYYY", "2006", "MMMM", "January", "MMM", "Jan", "MM", "01", "dddd", "Monday", "ddd", "Mon",
		"DD", "02", "D", "2", "HH", "15", "mm", "04", "ss", "05")
	return r.Replace(l)
}
