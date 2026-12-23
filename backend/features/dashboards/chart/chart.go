// Package chart draws a dashboard widget's result as an image without a
// browser (forge 48b-1a, 048's question 2): the same layout drawn to SVG in
// process and rasterised to PNG in a child process of this program, for
// reports sent by mail and to chat channels. It draws the kinds the
// browser's mui.chart and mui.metric draw (bar, stacked bar, line, area,
// pie, funnel, a number, a table) in the dashboard palette, with values
// formatted as the widget's spec says.
package chart

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Kinds are the kinds Draw knows; any other is drawn as a bar chart.
var Kinds = []string{"stat", "bar", "stackedBar", "line", "area", "pie", "funnel", "table"}

// Limits on what Draw takes.
const (
	MaxWidth  = 2000
	MaxHeight = 2000
	MaxPoints = 500 // x values; more are cut
	MaxSeries = 7   // plus Other
)

// Chart is what Draw draws: the x labels and a series per measure, each
// series a value per x.
type Chart struct {
	Kind     string   `json:"kind"`
	Title    string   `json:"title,omitempty"`
	X        []string `json:"x"`
	Series   []Series `json:"series"`
	Format   string   `json:"format,omitempty"`   // number, money, percent, duration, or a figure's unit (figures.Say)
	Currency string   `json:"currency,omitempty"` // for money; USD when empty
	Width    int      `json:"width,omitempty"`    // 800 when 0
	Height   int      `json:"height,omitempty"`   // 400 when 0
	Dark     bool     `json:"dark,omitempty"`
	Scale    float64  `json:"scale,omitempty"` // PNG pixels per unit; 2 when 0
}

// Series is one measure's values, one per x.
type Series struct {
	Label  string    `json:"label"`
	Values []float64 `json:"values"`
	Other  bool      `json:"other,omitempty"`
	Plain  bool      `json:"plain,omitempty"` // a count: a plain number whatever the format
	Gaps   []int     `json:"gaps,omitempty"`  // the x without a value, where a line breaks off
}

// Measure names a group's value: as the spec's measure names it in a
// group's values, op and field to label it.
type Measure struct {
	Op    string `json:"op"`
	Field string `json:"field,omitempty"`
	As    string `json:"as,omitempty"`
	Label string `json:"label,omitempty"` // its name in the legend, in place of one made of op and field
}

// Group is one group of a widget's result, as Read widget gives it.
type Group struct {
	Key    any            `json:"key"`
	Label  string         `json:"label"`
	Values map[string]any `json:"values"`
}

// FromGroups makes a Chart of a widget's groups: x the groups' labels in
// their order, a series per measure (count when the spec names none).
func FromGroups(kind, title string, groups []Group, measures []Measure, format, currency string) Chart {
	if len(measures) == 0 {
		measures = []Measure{{Op: "count"}}
	}
	c := Chart{Kind: kind, Title: title, Format: format, Currency: currency}
	if len(groups) > MaxPoints {
		groups = groups[:MaxPoints]
	}
	for _, g := range groups {
		label := g.Label
		if label == "" {
			label = fmt.Sprint(g.Key)
		}
		c.X = append(c.X, label)
	}
	for _, m := range measures {
		as := m.As
		if as == "" {
			as = m.Op
			if m.Field != "" {
				as += "_" + m.Field
			}
		}
		s := Series{Label: MeasureLabel(m), Plain: m.Op == "count" && format != "percent"}
		for i, g := range groups {
			s.Values = append(s.Values, number(g.Values[as]))
			if _, given := g.Values[as]; !given {
				s.Gaps = append(s.Gaps, i)
			}
		}
		c.Series = append(c.Series, s)
	}
	return c
}

// FromJSON reads groups and a spec's measures, format and currency from
// the JSON values a graph holds.
func FromJSON(kind, title string, groups, spec any) (Chart, error) {
	var gs []Group
	raw, _ := json.Marshal(groups)
	if err := json.Unmarshal(raw, &gs); err != nil {
		return Chart{}, fmt.Errorf("groups are not a widget's groups: %v", err)
	}
	var s struct {
		Measures []Measure `json:"measures"`
		Format   string    `json:"format"`
		Currency string    `json:"currency"`
	}
	raw, _ = json.Marshal(spec)
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &s); err != nil {
			return Chart{}, fmt.Errorf("the spec is not a query spec: %v", err)
		}
	}
	return FromGroups(kind, title, gs, s.Measures, s.Format, s.Currency), nil
}

// MeasureLabel names a measure for a legend: Count, Sum of amount.
func MeasureLabel(m Measure) string {
	if m.Label != "" {
		return m.Label
	}
	field := strings.ReplaceAll(m.Field, "_", " ")
	switch m.Op {
	case "count":
		return "Count"
	case "sum":
		return "Sum of " + field
	case "avg":
		return "Average " + field
	case "min":
		return "Lowest " + field
	case "max":
		return "Highest " + field
	}
	if m.As != "" {
		return m.As
	}
	return strings.TrimSpace(m.Op + " " + field)
}

func number(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string: // decimals travel as text
		f, err := strconv.ParseFloat(n, 64)
		if err == nil {
			return f
		}
	}
	return 0
}

// normalized gives the chart its defaults and limits, and folds series past
// MaxSeries into Other.
func (c Chart) normalized() Chart {
	if c.Width <= 0 {
		c.Width = 800
	}
	if c.Height <= 0 {
		c.Height = 400
	}
	c.Width = min(max(c.Width, 200), MaxWidth)
	c.Height = min(max(c.Height, 120), MaxHeight)
	if c.Scale <= 0 {
		c.Scale = 2
	}
	c.Scale = min(c.Scale, 3)
	if len(c.X) > MaxPoints {
		c.X = c.X[:MaxPoints]
	}
	series := make([]Series, 0, len(c.Series))
	for _, s := range c.Series {
		v := make([]float64, len(c.X))
		for i := range v {
			if i < len(s.Values) && !math.IsNaN(s.Values[i]) && !math.IsInf(s.Values[i], 0) {
				v[i] = s.Values[i]
			}
		}
		series = append(series, Series{Label: s.Label, Values: v, Other: s.Other, Plain: s.Plain, Gaps: s.Gaps})
	}
	if len(series) > MaxSeries+1 {
		other := Series{Label: "Other", Other: true, Values: make([]float64, len(c.X))}
		for _, s := range series[MaxSeries:] {
			for i, v := range s.Values {
				other.Values[i] += v
			}
		}
		series = append(series[:MaxSeries:MaxSeries], other)
	}
	c.Series = series
	return c
}

// formats gives the format for a series' values: a count's is a plain number.
func (c Chart) formatOf(s Series) string {
	if s.Plain {
		return ""
	}
	return c.Format
}

// axisFormat is the format of the value axis: plain when every series is.
func (c Chart) axisFormat() string {
	for _, s := range c.Series {
		if !s.Plain {
			return c.Format
		}
	}
	return ""
}

// slices are a pie's: the first series' values by x, largest first, those
// past MaxSeries folded into Other; negatives and zeros left out.
func (c Chart) slices() (labels []string, values []float64, other []bool) {
	if len(c.Series) == 0 {
		return nil, nil, nil
	}
	type slice struct {
		label string
		v     float64
	}
	var all []slice
	for i, x := range c.X {
		if v := c.Series[0].Values[i]; v > 0 {
			all = append(all, slice{x, v})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].v > all[j].v })
	rest := 0.0
	for i, s := range all {
		if i < MaxSeries || len(all) == MaxSeries+1 {
			labels, values, other = append(labels, s.label), append(values, s.v), append(other, false)
		} else {
			rest += s.v
		}
	}
	if rest > 0 {
		labels, values, other = append(labels, "Other"), append(values, rest), append(other, true)
	}
	return labels, values, other
}
