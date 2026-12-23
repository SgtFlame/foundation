package operator

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// part is one of health's, without what only a page needs.
type part struct {
	Part   string `json:"part"`
	State  string `json:"state"`
	Why    string `json:"why,omitempty"`
	Since  string `json:"since,omitempty"`
	Lasted string `json:"lasted,omitempty"`
	Detail string `json:"detail,omitempty"`
}

func (d Deps) health(call tools.Call) (tools.Result, error) {
	a, err := tools.Decode[struct{ At, TimeZone string }](call)
	if err != nil {
		return tools.Result{}, err
	}
	loc, err := d.zone(call.ServiceArgs, a.TimeZone)
	if err != nil {
		return tools.Result{}, err
	}
	now := time.Now()
	at, err := clock(a.At, loc, now)
	if err != nil {
		return tools.Result{}, err
	}
	if at.After(now) {
		at = now
	}
	h := d.Figures.Health(call.Context(), at)
	bad, fine, text := []part{}, []string{}, []string{h.Title + ". " + h.Text}
	for _, s := range h.Services {
		if s.State == figures.Fine {
			fine = append(fine, s.Title)
			continue
		}
		p := part{Part: s.Title, State: s.Word, Why: s.Why, Lasted: s.Lasted, Detail: s.Detail}
		if s.Since != nil {
			p.Since = when(time.Unix(*s.Since, 0), loc)
		}
		bad = append(bad, p)
		text = append(text, fmt.Sprintf("%s: %s, %s %s", s.Title, s.Word, s.Why, s.Lasted))
	}
	gauges := map[string]string{}
	for _, g := range h.Gauges {
		gauges[g.Label] = strings.TrimSpace(g.Text + " " + g.Caption)
	}
	link := page("/health")
	if now.Sub(at) > 2*time.Minute {
		w, _ := figures.Between(at.Add(-time.Hour), at)
		link = page("/health/" + between(w))
	}
	return tools.Result{
		Content:  map[string]any{"at": when(at, loc), "timeZone": loc.String(), "overall": h.Title, "about": h.Text, "attention": bad, "fine": fine, "used": gauges},
		Summary:  h.Title,
		Segments: []retrieval.Scored{seen("Health at "+when(at, loc), strings.Join(text, "\n"), link)},
	}, nil
}

func (d Deps) metrics(call tools.Call) (tools.Result, error) {
	a, err := tools.Decode[struct {
		Search, Metric string
		Limit          int
	}](call)
	if err != nil {
		return tools.Result{}, err
	}
	now := time.Now()
	if a.Metric != "" {
		r := d.Figures.Labels(call.Context(), a.Metric, now)
		if r.Away != "" {
			return tools.Result{}, fmt.Errorf("%s", r.Away)
		}
		labels := map[string]any{}
		for k, vs := range r.Labels {
			out := []string{}
			for _, v := range vs[:min(len(vs), 40)] {
				if v.Name != v.Value {
					out = append(out, v.Value+" ("+v.Name+")")
				} else {
					out = append(out, v.Value)
				}
			}
			labels[k] = map[string]any{"values": out, "count": len(vs)}
		}
		return tools.Result{Content: map[string]any{"metric": a.Metric, "labels": labels}, Summary: fmt.Sprintf("%d labels of %s", len(labels), a.Metric)}, nil
	}
	r := d.Figures.Metrics(call.Context(), now)
	words := strings.Fields(strings.ToLower(a.Search))
	type found struct {
		Name   string   `json:"name"`
		Says   string   `json:"says"`
		Kind   string   `json:"kind"`
		Unit   string   `json:"unit,omitempty"`
		Labels []string `json:"labels,omitempty"`
		Heard  bool     `json:"heard"`
		score  int
	}
	all := []found{}
	for _, m := range r.Metrics {
		in, n := strings.ToLower(strings.ReplaceAll(m.Name, "_", " ")+" "+m.Help), 0
		for _, w := range words {
			if strings.Contains(in, strings.TrimSuffix(w, "s")) {
				n++
			}
		}
		if n > 0 || len(words) == 0 {
			all = append(all, found{Name: m.Name, Says: m.Help, Kind: string(m.Kind), Unit: string(m.Unit), Labels: m.Labels, Heard: m.Heard, score: n})
		}
	}
	slices.SortStableFunc(all, func(a, b found) int { return cmp.Compare(b.score, a.score) })
	count := len(all)
	all = all[:min(count, cmp.Or(max(a.Limit, 0), 15), 60)]
	return tools.Result{Content: map[string]any{"metrics": all, "count": count, "away": r.Away}, Summary: fmt.Sprintf("Found %d metrics", count)}, nil
}

// line is one series in words: what a person would say of the chart.
type line struct {
	Name    string `json:"name"`
	Least   string `json:"least"`
	Most    string `json:"most"`
	MostAt  string `json:"mostAt"`
	Average string `json:"average"`
	Last    string `json:"last"`
	LastAt  string `json:"lastAt,omitempty"` // when it ended before the window did
	Jumped  string `json:"jumped,omitempty"`
	Peak    string `json:"peak,omitempty"` // it rose and came back
	Before  string `json:"before,omitempty"`
	mean    float64
	most    float64
}

func summary(points []figures.Point) (least, most, mean, last float64, mostAt float64) {
	least, most = math.Inf(1), math.Inf(-1)
	for _, p := range points {
		least = min(least, p[1])
		if p[1] > most {
			most, mostAt = p[1], p[0]
		}
		mean += p[1] / float64(len(points))
		last = p[1]
	}
	return
}

// jump finds the moment that best splits a line in two levels, told only
// when they are clearly apart: by half of the higher, and by more than the
// line wavers about them.
func jump(points []figures.Point) (at, was, is float64, ok bool) {
	n := len(points)
	if n < 8 {
		return
	}
	total, squares := 0.0, 0.0
	for _, p := range points {
		total += p[1]
		squares += p[1] * p[1]
	}
	best, sum, k := math.Inf(1), 0.0, 0
	for i := 1; i < n; i++ {
		sum += points[i-1][1]
		a, b := sum/float64(i), (total-sum)/float64(n-i)
		// what is left of the squares about the two means
		if left := squares - a*a*float64(i) - b*b*float64(n-i); i >= 2 && n-i >= 2 && left < best {
			best, k, was, is = left, i, a, b
		}
	}
	if k == 0 {
		return
	}
	apart, higher := math.Abs(is-was), max(math.Abs(is), math.Abs(was))
	wavers := math.Sqrt(max(best, 0) / float64(n))
	return points[k][0], was, is, apart > higher/2 && apart > 1.5*wavers
}

// peak finds the stretch about a line's highest point in which it was
// above halfway from its usual level to that point, when the point is far
// above the usual.
func peak(points []figures.Point) (from, to, above float64, ok bool) {
	n := len(points)
	if n < 8 {
		return
	}
	sorted, top := make([]float64, n), 0
	for i, p := range points {
		sorted[i] = p[1]
		if p[1] > points[top][1] {
			top = i
		}
	}
	slices.Sort(sorted)
	usual := sorted[n/2]
	if points[top][1] <= 0 || points[top][1] < 3*usual {
		return
	}
	above = (usual + points[top][1]) / 2
	a, b := top, top
	for a > 0 && points[a-1][1] >= above {
		a--
	}
	for b < n-1 && points[b+1][1] >= above {
		b++
	}
	return points[a][0], points[b][0], above, true
}

var ofLabel = regexp.MustCompile(`\$[a-z]+`)

func (d Deps) query(call tools.Call) (tools.Result, error) {
	a, err := tools.Decode[struct {
		span
		Expr, Legend, Unit, Before, Title string
	}](call)
	if err != nil {
		return tools.Result{}, err
	}
	w, loc, err := d.window(call.ServiceArgs, a.span, "1h")
	if err != nil {
		return tools.Result{}, err
	}
	r := d.Figures.Over(call.Context(), call.ServiceArgs, figures.RangeParams{Panels: []figures.Panel{{Key: "q", Expr: a.Expr, Legend: a.Legend, Before: a.Before}}}, w)
	if r.Away != "" {
		return tools.Result{}, fmt.Errorf("%s", r.Away)
	}
	got := r.Panels["q"]
	if p := got.Problem; p != nil {
		return tools.Result{}, fmt.Errorf("the expression cannot be read: %s", p.Message)
	}
	unit := cmp.Or(a.Unit, "count")
	earlier := map[string]string{}
	for _, l := range got.Before {
		if len(l.Points) > 0 {
			_, most, mean, _, _ := summary(l.Points)
			earlier[l.Key] = fmt.Sprintf("average %s, most %s", figures.Say(mean, unit), figures.Say(most, unit))
		}
	}
	lines := []line{}
	for _, l := range got.Series {
		if len(l.Points) == 0 {
			continue
		}
		least, most, mean, last, at := summary(l.Points)
		o := line{Name: cmp.Or(l.Label, "all"), Least: figures.Say(least, unit), Most: figures.Say(most, unit), MostAt: unix(at, loc), Average: figures.Say(mean, unit), Last: figures.Say(last, unit), mean: mean, most: most}
		if end := l.Points[len(l.Points)-1][0]; float64(w.To.Unix())-end > 3*w.Step.Seconds()+60 {
			o.LastAt = unix(end, loc)
		}
		if at, was, is, ok := jump(l.Points); ok {
			o.Jumped = fmt.Sprintf("at %s, from about %s to about %s", unix(at, loc), figures.Say(was, unit), figures.Say(is, unit))
		} else if from, to, above, ok := peak(l.Points); ok {
			o.Peak = fmt.Sprintf("above %s from %s to %s", figures.Say(above, unit), unix(from, loc), unix(to, loc))
		}
		if a.Before != "" {
			o.Before = cmp.Or(earlier[l.Key], "nothing measured then")
		}
		lines = append(lines, o)
	}
	slices.SortStableFunc(lines, func(a, b line) int { return cmp.Compare(b.most, a.most) })
	count := len(lines)
	lines = lines[:min(count, 20)]
	title := cmp.Or(clip(a.Title, 80), clip(ofLabel.ReplaceAllString(a.Expr, "…"), 80))
	text := []string{when(w.From, loc) + " to " + when(w.To, loc) + ", " + a.Expr}
	for _, l := range lines[:min(count, 6)] {
		text = append(text, strings.TrimSpace(fmt.Sprintf("%s: average %s, most %s at %s. %s", l.Name, l.Average, l.Most, l.MostAt, l.Jumped+l.Peak)))
	}
	content := told(w, loc)
	content["lines"], content["count"] = lines, count
	if a.Before != "" {
		content["before"] = "each line's before is the same stretch " + map[string]string{"1d": "a day", "1w": "a week"}[a.Before] + " earlier"
	}
	if count == 0 {
		content["note"] = "Nothing was measured: look the metric up with monitoring.metrics, and its labels' values. A figure that exists only while something is wrong has no line when all is well."
	}
	return tools.Result{Content: content, Summary: fmt.Sprintf("%s: %d lines", title, count),
		Segments: []retrieval.Scored{seen("Chart: "+title, strings.Join(text, "\n"),
			explorer(map[string]any{"expr": a.Expr, "logs": "", "legend": a.Legend, "unit": unit, "before": a.Before, "stacked": false, "title": title}, w))}}, nil
}
