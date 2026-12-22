package figures

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Window is the stretch of time a page shows.
type Window struct {
	From, To time.Time
	Step     time.Duration
	// Live moves on with the clock; one between two times does not.
	Live bool
}

// Ranges are the windows a page offers, with a point as often as is worth
// drawing.
var Ranges = map[string]struct{ Span, Step time.Duration }{
	"1h":  {time.Hour, 15 * time.Second},
	"1d":  {24 * time.Hour, 5 * time.Minute},
	"1w":  {7 * 24 * time.Hour, 30 * time.Minute},
	"30d": {30 * 24 * time.Hour, 2 * time.Hour},
}

var between = regexp.MustCompile(`^(\d{9,11})-(\d{9,11})$`)

// WindowOf reads a range: 1h, 1d, 1w, 30d, or two times in Unix seconds
// (from-to), as dragging over a chart chooses. Its times lie on the step's
// own grid, so readers a moment apart ask for the same.
func WindowOf(text string, now time.Time) (Window, bool) {
	if text == "" {
		text = "1h"
	}
	if r, ok := Ranges[text]; ok {
		to := now.Truncate(r.Step)
		return Window{From: to.Add(-r.Span), To: to, Step: r.Step, Live: true}, true
	}
	m := between.FindStringSubmatch(text)
	if m == nil {
		return Window{}, false
	}
	a, _ := strconv.ParseInt(m[1], 10, 64)
	b, _ := strconv.ParseInt(m[2], 10, 64)
	span := time.Duration(b-a) * time.Second
	if span < time.Minute || span > 400*24*time.Hour {
		return Window{}, false
	}
	step := max(Tick, (span / 300).Truncate(Tick))
	return Window{From: time.Unix(a, 0).Truncate(step), To: time.Unix(b, 0).Truncate(step), Step: step}, true
}

// Every is the stretch a rate is taken over at each point: the step, but
// long enough to hold a few figures.
func (w Window) Every() time.Duration { return max(w.Step, time.Minute) }

func seconds(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) + "s" }

var variable = regexp.MustCompile(`\$([a-z]+)`)

// Fill puts a window and what a page is about into an expression: $every
// is the stretch for rates, $range the whole window, and any other name a
// value of vars, for a matcher ({machine=~"$machine"}), where one left out
// matches everything. A value is matched as it is, never as a pattern.
func Fill(expr string, w Window, vars map[string]string) string {
	return variable.ReplaceAllStringFunc(expr, func(m string) string {
		switch m[1:] {
		case "every":
			return seconds(w.Every())
		case "range":
			return seconds(w.To.Sub(w.From))
		}
		v := vars[m[1:]]
		if v == "" || v == "-" {
			return ".*"
		}
		if len(v) > 200 {
			v = v[:200]
		}
		quoted := strconv.Quote(regexp.QuoteMeta(v))
		return strings.TrimSuffix(strings.TrimPrefix(quoted, `"`), `"`)
	})
}
