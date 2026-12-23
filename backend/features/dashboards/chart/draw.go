package chart

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"slices"
	"sync"
)

// The dashboard palette (frontend common components/charts/palette.ts), in
// its fixed order, with a neutral Other.
var (
	lightSeries = []string{"#2a78d6", "#eb6834", "#1baf7a", "#eda100", "#e87ba4", "#008300", "#6250d6", "#e34948"}
	darkSeries  = []string{"#3987e5", "#d95926", "#199e70", "#c98500", "#d55181", "#008300", "#9085e9", "#e66767"}
)

type theme struct {
	bg, text, muted, divider, other color.NRGBA
	series                          []color.NRGBA
}

func parse(h string) color.NRGBA {
	var r, g, b uint8
	fmt.Sscanf(h, "#%02x%02x%02x", &r, &g, &b)
	return color.NRGBA{r, g, b, 255}
}

func themeOf(dark bool) theme {
	t := theme{bg: parse("#ffffff"), text: parse("#1f1f1f"), muted: parse("#5f6368"), divider: parse("#e3e3e3"), other: parse("#a3a29d")}
	src := lightSeries
	if dark {
		t = theme{bg: parse("#1e1e1e"), text: parse("#f5f5f5"), muted: parse("#b0b0b0"), divider: parse("#3a3a3a"), other: parse("#7c7b76")}
		src = darkSeries
	}
	for _, h := range src {
		t.series = append(t.series, parse(h))
	}
	return t
}

func (t theme) color(i int, other bool) color.NRGBA {
	if other || i >= len(t.series) {
		return t.other
	}
	return t.series[i]
}

func alpha(c color.NRGBA, a float64) color.NRGBA {
	c.A = uint8(a * 255)
	return c
}

// One drawing at a time: the fonts' faces keep state while measuring.
var drawMu sync.Mutex

// SVG draws the chart as an SVG document.
func SVG(c Chart) []byte {
	drawMu.Lock()
	defer drawMu.Unlock()
	c = c.normalized()
	t := themeOf(c.Dark)
	s := &svgCanvas{}
	fmt.Fprintf(&s.b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="Go, 'Helvetica Neue', Arial, sans-serif">`+"\n", c.Width, c.Height, c.Width, c.Height)
	s.rect(0, 0, float64(c.Width), float64(c.Height), t.bg)
	layout(c, t, s)
	s.b.WriteString("</svg>\n")
	return s.b.Bytes()
}

// PNG draws the chart as a PNG, Scale pixels per unit, in this process:
// a server calls it through Child.
func PNG(c Chart) ([]byte, error) {
	drawMu.Lock()
	defer drawMu.Unlock()
	c = c.normalized()
	t := themeOf(c.Dark)
	r := newRaster(c.Width, c.Height, c.Scale, t.bg)
	layout(c, t, r)
	var b bytes.Buffer
	if err := png.Encode(&b, r.img); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

const pad = 16.0

func layout(c Chart, t theme, cv canvas) {
	W, H := float64(c.Width), float64(c.Height)
	top := pad
	if c.Title != "" {
		cv.text(pad, pad+15, fit(c.Title, 16, W-2*pad, true), 16, t.text, start, true)
		top += 30
	}
	box := rect{pad, top, W - pad, H - pad}
	empty := len(c.X) == 0 || len(c.Series) == 0
	if c.Kind == "stat" {
		stat(c, t, cv, box)
		return
	}
	if empty {
		cv.text(W/2, (box.y0+box.y1)/2, "No data", 14, t.muted, middle, false)
		return
	}
	switch c.Kind {
	case "pie":
		pie(c, t, cv, box)
	case "funnel":
		funnel(c, t, cv, box)
	case "table":
		table(c, t, cv, box)
	default:
		cartesian(c, t, cv, box)
	}
}

type rect struct{ x0, y0, x1, y1 float64 }

func stat(c Chart, t theme, cv canvas, b rect) {
	v := 0.0
	if len(c.Series) > 0 {
		for _, x := range c.Series[0].Values {
			v += x
		}
	}
	text := ""
	if len(c.Series) > 0 {
		text = Format(v, c.formatOf(c.Series[0]), c.Currency)
	}
	if len(c.X) == 0 || len(c.Series) == 0 {
		text = "—"
	}
	size := math.Min(56, (b.y1-b.y0)*0.6)
	for size > 12 && textWidth(text, size, true) > b.x1-b.x0 {
		size -= 2
	}
	cv.text((b.x0+b.x1)/2, (b.y0+b.y1)/2+size*0.35, text, size, t.text, middle, true)
}

// legend draws the series' swatches in rows from y, returning the height.
func legend(cv canvas, t theme, labels []string, other []bool, x0, x1, y float64, draw bool) float64 {
	x, rows := x0, 1
	for i, l := range labels {
		l = fit(l, 12, x1-x0-18, false)
		w := 14 + textWidth(l, 12, false) + 16
		if x > x0 && x+w > x1 {
			x, rows = x0, rows+1
		}
		if draw {
			yy := y + float64(rows-1)*20
			cv.rect(x, yy, 10, 10, t.color(i, other[i]))
			cv.text(x+14, yy+9.5, l, 12, t.text, start, false)
		}
		x += w
	}
	return float64(rows) * 20
}

func seriesLabels(c Chart) ([]string, []bool) {
	var l []string
	var o []bool
	for _, s := range c.Series {
		l, o = append(l, s.Label), append(o, s.Other)
	}
	return l, o
}

func cartesian(c Chart, t theme, cv canvas, b rect) {
	stacked := c.Kind == "stackedBar"
	bars := c.Kind == "bar" || stacked || !slices.Contains([]string{"line", "area"}, c.Kind)
	labels, other := seriesLabels(c)
	if len(c.Series) > 1 {
		h := legend(cv, t, labels, other, b.x0, b.x1, 0, false)
		legend(cv, t, labels, other, b.x0, b.x1, b.y1-h+4, true)
		b.y1 -= h + 4
	}
	// the value range
	lo, hi := 0.0, 0.0
	for i := range c.X {
		pos, neg := 0.0, 0.0
		for _, s := range c.Series {
			v := s.Values[i]
			if stacked || c.Kind == "area" && len(c.Series) > 1 {
				if v >= 0 {
					pos += v
				} else {
					neg += v
				}
			} else {
				pos, neg = math.Max(pos, v), math.Min(neg, v)
			}
		}
		hi, lo = math.Max(hi, pos), math.Min(lo, neg)
	}
	from, to, step := niceScale(lo, hi)
	var ticks []string
	labelW := 0.0
	for v := from; v <= to+step/2; v += step {
		s := Compact(v, c.axisFormat(), c.Currency)
		ticks = append(ticks, s)
		labelW = math.Max(labelW, textWidth(s, 11, false))
	}
	plot := rect{b.x0 + labelW + 8, b.y0 + 6, b.x1, b.y1 - 22}
	y := func(v float64) float64 { return plot.y1 - (v-from)/(to-from)*(plot.y1-plot.y0) }
	for i, s := range ticks {
		v := from + float64(i)*step
		cv.line([]pt{{plot.x0, y(v)}, {plot.x1, y(v)}}, t.divider, 1)
		cv.text(plot.x0-8, y(v)+4, s, 11, t.muted, end, false)
	}
	n := len(c.X)
	band := (plot.x1 - plot.x0) / float64(n)
	// x labels: every k-th, so none overlap
	widest := 0.0
	for _, x := range c.X {
		widest = math.Max(widest, math.Min(textWidth(x, 11, false), 140))
	}
	k := max(1, int(math.Ceil((widest+8)/band)))
	for i, x := range c.X {
		if i%k == 0 {
			cv.text(plot.x0+band*(float64(i)+0.5), plot.y1+16, fit(x, 11, band*float64(k)-6, false), 11, t.muted, middle, false)
		}
	}
	if bars {
		inner := band * 0.72
		w := inner
		if !stacked {
			w = inner / float64(len(c.Series))
		}
		for i := range c.X {
			x := plot.x0 + band*float64(i) + (band-inner)/2
			pos, neg := 0.0, 0.0
			for j, s := range c.Series {
				v := s.Values[i]
				col := t.color(j, s.Other)
				if stacked {
					base := pos
					if v < 0 {
						base = neg
						neg += v
					} else {
						pos += v
					}
					y0, y1 := y(base), y(base+v)
					cv.rect(x, math.Min(y0, y1), w, math.Abs(y1-y0), col)
				} else {
					y0, y1 := y(0), y(v)
					cv.rect(x+w*float64(j)+0.5, math.Min(y0, y1), w-1, math.Abs(y1-y0), col)
				}
			}
		}
		return
	}
	// line and area
	cum := make([]float64, n)
	for j, s := range c.Series {
		col := t.color(j, s.Other)
		var top, base []pt
		for i := range c.X {
			x := plot.x0 + band*(float64(i)+0.5)
			b0 := 0.0
			if c.Kind == "area" && len(c.Series) > 1 {
				b0 = cum[i]
				cum[i] += s.Values[i]
			}
			top = append(top, pt{x, y(b0 + s.Values[i])})
			base = append(base, pt{x, y(b0)})
		}
		if c.Kind == "area" && n > 1 {
			slices.Reverse(base)
			cv.poly(append(slices.Clone(top), base...), alpha(col, 0.25))
		}
		if n == 1 {
			cv.poly(arc(top[0], 3.5, 0, 0, 2*math.Pi), col)
			continue
		}
		// A line breaks off where nothing was measured
		from := 0
		for _, gap := range append(slices.Clone(s.Gaps), n) {
			if part := top[min(from, n):min(gap, n)]; len(part) > 1 {
				cv.line(part, col, 2)
			} else if len(part) == 1 {
				cv.poly(arc(part[0], 1.5, 0, 0, 2*math.Pi), col)
			}
			from = gap + 1
		}
	}
}

func pie(c Chart, t theme, cv canvas, b rect) {
	labels, values, other := c.slices()
	if len(values) == 0 {
		cv.text((b.x0+b.x1)/2, (b.y0+b.y1)/2, "No data", 14, t.muted, middle, false)
		return
	}
	total := 0.0
	for _, v := range values {
		total += v
	}
	h := b.y1 - b.y0
	r := math.Min(h/2, (b.x1-b.x0)*0.25)
	center := pt{b.x0 + r + 8, b.y0 + h/2}
	a := 0.0
	for i, v := range values {
		a1 := a + v/total*2*math.Pi
		cv.poly(arc(center, r, r*0.55, a, a1), t.color(i, other[i]))
		if len(values) > 1 {
			cv.line([]pt{{center.x + r*0.55*math.Sin(a), center.y - r*0.55*math.Cos(a)}, {center.x + r*math.Sin(a), center.y - r*math.Cos(a)}}, t.bg, 1.5)
		}
		a = a1
	}
	pf := c.formatOf(c.Series[0])
	cv.text(center.x, center.y+6, Compact(total, pf, c.Currency), 16, t.text, middle, true)
	// the legend beside it, with each value
	x := center.x + r + 32
	rowH := math.Min(24, h/float64(len(values)))
	y0 := center.y - rowH*float64(len(values))/2
	for i, l := range labels {
		y := y0 + rowH*float64(i)
		value := Format(values[i], pf, c.Currency)
		vw := textWidth(value, 12, true)
		cv.rect(x, y+rowH/2-5, 10, 10, t.color(i, other[i]))
		cv.text(x+16, y+rowH/2+4, fit(l, 12, b.x1-x-16-vw-12, false), 12, t.text, start, false)
		cv.text(b.x1, y+rowH/2+4, value, 12, t.text, end, true)
	}
}

func funnel(c Chart, t theme, cv canvas, b rect) {
	vals := c.Series[0].Values
	top := 0.0
	for _, v := range vals {
		top = math.Max(top, v)
	}
	n := float64(len(vals))
	rowH := (b.y1 - b.y0) / n
	mid := (b.x0 + b.x1) / 2
	for i, v := range vals {
		w := (b.x1 - b.x0) * 0.6
		if top > 0 {
			w *= math.Max(v, 0) / top
		}
		y := b.y0 + rowH*float64(i)
		cv.rect(mid-w/2, y+2, math.Max(w, 2), rowH-4, t.color(0, false))
		cv.text(b.x0, y+rowH/2+4, fit(c.X[i], 12, (b.x1-b.x0)*0.2-8, false), 12, t.text, start, false)
		cv.text(b.x1, y+rowH/2+4, Format(v, c.formatOf(c.Series[0]), c.Currency), 12, t.text, end, true)
	}
}

func table(c Chart, t theme, cv canvas, b rect) {
	cols := len(c.Series)
	colW := math.Min(160, (b.x1-b.x0)*0.5/float64(cols))
	labelW := b.x1 - b.x0 - colW*float64(cols)
	rowH := 24.0
	rows := int((b.y1 - b.y0) / rowH)
	y := b.y0 + 16
	for j, s := range c.Series {
		cv.text(b.x0+labelW+colW*float64(j+1), y, fit(s.Label, 12, colW-8, true), 12, t.muted, end, true)
	}
	cv.line([]pt{{b.x0, y + 7}, {b.x1, y + 7}}, t.divider, 1)
	shown := len(c.X)
	if shown > rows-1 {
		shown = max(rows-2, 0)
	}
	for i := 0; i < shown; i++ {
		y += rowH
		cv.text(b.x0, y, fit(c.X[i], 12, labelW-8, false), 12, t.text, start, false)
		for j, s := range c.Series {
			cv.text(b.x0+labelW+colW*float64(j+1), y, Format(s.Values[i], c.formatOf(s), c.Currency), 12, t.text, end, false)
		}
		cv.line([]pt{{b.x0, y + 7}, {b.x1, y + 7}}, t.divider, 1)
	}
	if shown < len(c.X) {
		cv.text(b.x0, y+rowH, fmt.Sprintf("and %d more", len(c.X)-shown), 12, t.muted, start, false)
	}
}
