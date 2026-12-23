package dashboards

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
)

// Figures is a question of what the deployment measured, as the Explorer
// asks it (forge 72c-2): a MetricsQL expression, or a LogsQL query ending
// in stats.
type Figures struct {
	Expr    string `json:"expr,omitempty"`
	Logs    string `json:"logs,omitempty"`
	Legend  string `json:"legend,omitempty"`
	Unit    string `json:"unit,omitempty"`
	Before  string `json:"before,omitempty"` // 1d or 1w: the same stretch that much earlier too
	Stacked bool   `json:"stacked,omitempty"`
	Title   string `json:"title,omitempty"`
}

// Shown is a metric widget's answer: what chart.timeSeries draws, and the
// same as groups and measures for a report's image and its summary.
type Shown struct {
	From    int64            `json:"from"`
	To      int64            `json:"to"`
	Step    int64            `json:"step"`
	Away    string           `json:"away,omitempty"`
	Series  []figures.Line   `json:"series"`
	Before  []figures.Line   `json:"before,omitempty"`
	Marks   []figures.Mark   `json:"marks,omitempty"`
	Problem *figures.Problem `json:"problem,omitempty"`

	Groups   []any     `json:"-"`
	Measures []any     `json:"-"`
	Next     time.Time `json:"-"` // when there is more to show
}

// A report draws at most this many points and lines, the highest lines
// first: a mean of lines too many to name would say nothing.
const (
	reportPoints = 60
	reportLines  = 7
)

// ReadFigures reads a metric widget over its dashboard's range (30 days
// when it has none) as args' principal, who must be allowed to see the
// deployment's figures: the root tenant alone holds them.
func ReadFigures(args features.ServiceArgs, d figures.Deps, q Figures, f Filters, now time.Time) (Shown, error) {
	p, ctx := args.Principal, args.Context()
	if p.TenantID != features.RootTenantID || !authz.Check(ctx, p, "infra.read", authz.Tenant(p)).Allowed {
		return Shown{}, log.Code("access_denied").Errorf("you may not see what the deployment measures")
	}
	if q.Expr == "" && q.Logs == "" {
		return Shown{}, log.Code("bad_spec").Errorf("the widget asks for no figures")
	}
	loc := time.UTC
	if f.Zone != "" {
		l, err := time.LoadLocation(f.Zone)
		if err != nil {
			return Shown{}, log.Code("bad_spec").Errorf("there is no time zone %q", f.Zone)
		}
		loc = l
	}
	from, to, _, ok := Range(f.Range, now, loc)
	if !ok {
		from, to = now.AddDate(0, 0, -30), now
	}
	live := !to.Before(now)
	if live { // a month just begun still shows an hour
		to = now
		if to.Sub(from) < time.Hour {
			from = to.Add(-time.Hour)
		}
	}
	w, ok := figures.Between(from, to)
	if !ok {
		return Shown{}, log.Code("bad_spec").Errorf("figures are shown over at most 400 days")
	}
	r := d.Over(ctx, args, figures.RangeParams{Panels: []figures.Panel{{Key: "w", Expr: q.Expr, Logs: q.Logs, Legend: q.Legend, Before: q.Before}}}, w)
	drawn := r.Panels["w"]
	s := Shown{From: r.From, To: r.To, Step: r.Step, Away: r.Away, Series: drawn.Series, Before: drawn.Before, Marks: r.Marks, Problem: drawn.Problem}
	if live {
		s.Next = w.To.Add(w.Step)
	}
	s.groups(w, loc)
	return s, nil
}

// groups thins the lines to what a report draws: the mean of each stretch,
// and nothing where nothing was measured.
func (s *Shown) groups(w figures.Window, loc *time.Location) {
	s.Groups, s.Measures = []any{}, []any{}
	type line struct {
		figures.Line
		mean float64
	}
	lines := make([]line, 0, len(s.Series))
	for _, l := range s.Series {
		sum := 0.0
		for _, p := range l.Points {
			sum += p[1]
		}
		lines = append(lines, line{l, sum / math.Max(1, float64(len(l.Points)))})
	}
	if len(lines) > reportLines {
		slices.SortStableFunc(lines, func(a, b line) int { return cmp.Compare(b.mean, a.mean) })
		lines = lines[:reportLines]
		slices.SortStableFunc(lines, func(a, b line) int { return cmp.Compare(a.Label, b.Label) })
	}
	span := w.To.Sub(w.From)
	each := span / reportPoints
	form := "Jan 2"
	if span <= 48*time.Hour {
		form = "15:04"
	} else if span <= 8*24*time.Hour {
		form = "Jan 2 15:04"
	}
	sums, counts := make([][]float64, len(lines)), make([][]int, len(lines))
	for i, l := range lines {
		s.Measures = append(s.Measures, map[string]any{"as": fmt.Sprintf("line%d", i), "label": l.Label})
		sums[i], counts[i] = make([]float64, reportPoints), make([]int, reportPoints)
		for _, p := range l.Points {
			at := time.Duration((p[0] - float64(s.From)) * float64(time.Second))
			n := min(max(int(at/each), 0), reportPoints-1)
			sums[i][n] += p[1]
			counts[i][n]++
		}
	}
	if len(lines) == 0 {
		return
	}
	for n := range reportPoints {
		at := w.From.Add(time.Duration(n) * each)
		values := map[string]any{}
		for i := range lines {
			if counts[i][n] > 0 {
				values[fmt.Sprintf("line%d", i)] = sums[i][n] / float64(counts[i][n])
			}
		}
		s.Groups = append(s.Groups, map[string]any{"key": at.UTC().Format(time.RFC3339), "label": at.In(loc).Format(form), "values": values})
	}
}
