package chart

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

type pt struct{ x, y float64 }

type anchor int

const (
	start anchor = iota
	middle
	end
)

// canvas is what a layout draws on: the SVG writer and the rasteriser draw
// the same calls, and both measure text with the Go fonts, so the PNG and
// the SVG agree.
type canvas interface {
	rect(x, y, w, h float64, fill color.NRGBA)
	poly(points []pt, fill color.NRGBA)
	line(points []pt, stroke color.NRGBA, width float64)
	text(x, y float64, s string, size float64, fill color.NRGBA, a anchor, bold bool)
}

// Fonts, parsed once.
var (
	fontsOnce sync.Once
	regular   *opentype.Font
	boldFont  *opentype.Font
	facesMu   sync.Mutex
	faces     = map[faceKey]font.Face{}
)

type faceKey struct {
	size float64
	bold bool
}

func face(size float64, bold bool) font.Face {
	fontsOnce.Do(func() {
		regular, _ = opentype.Parse(goregular.TTF)
		boldFont, _ = opentype.Parse(gobold.TTF)
	})
	facesMu.Lock()
	defer facesMu.Unlock()
	k := faceKey{size, bold}
	if f, ok := faces[k]; ok {
		return f
	}
	src := regular
	if bold {
		src = boldFont
	}
	f, _ := opentype.NewFace(src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	faces[k] = f
	return f
}

func textWidth(s string, size float64, bold bool) float64 {
	return float64(font.MeasureString(face(size, bold), s)) / 64
}

// fit cuts s with an ellipsis to fit width.
func fit(s string, size, width float64, bold bool) string {
	if textWidth(s, size, bold) <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 {
		r = r[:len(r)-1]
		if t := strings.TrimSpace(string(r)) + "…"; textWidth(t, size, bold) <= width {
			return t
		}
	}
	return ""
}

// The SVG writer.

type svgCanvas struct{ b bytes.Buffer }

func hex(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

func opacity(c color.NRGBA) string {
	if c.A == 255 {
		return ""
	}
	return fmt.Sprintf(` fill-opacity="%.2f"`, float64(c.A)/255)
}

func f(v float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

func (s *svgCanvas) rect(x, y, w, h float64, fill color.NRGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	fmt.Fprintf(&s.b, `<rect x="%s" y="%s" width="%s" height="%s" fill="%s"%s/>`+"\n", f(x), f(y), f(w), f(h), hex(fill), opacity(fill))
}

func points(ps []pt) string {
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = f(p.x) + "," + f(p.y)
	}
	return strings.Join(parts, " ")
}

func (s *svgCanvas) poly(ps []pt, fill color.NRGBA) {
	fmt.Fprintf(&s.b, `<polygon points="%s" fill="%s"%s/>`+"\n", points(ps), hex(fill), opacity(fill))
}

func (s *svgCanvas) line(ps []pt, stroke color.NRGBA, width float64) {
	fmt.Fprintf(&s.b, `<polyline points="%s" fill="none" stroke="%s" stroke-width="%s" stroke-linejoin="round" stroke-linecap="round"/>`+"\n", points(ps), hex(stroke), f(width))
}

func (s *svgCanvas) text(x, y float64, t string, size float64, fill color.NRGBA, a anchor, bold bool) {
	anchors := [...]string{"start", "middle", "end"}
	weight := ""
	if bold {
		weight = ` font-weight="bold"`
	}
	fmt.Fprintf(&s.b, `<text x="%s" y="%s" font-size="%s" fill="%s" text-anchor="%s"%s>%s</text>`+"\n", f(x), f(y), f(size), hex(fill), anchors[a], weight, escape(t))
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

// The rasteriser: shapes through x/image/vector, text with the Go fonts,
// every coordinate times the scale.

type rasterCanvas struct {
	img   *image.RGBA
	scale float64
	z     *vector.Rasterizer
}

func newRaster(w, h int, scale float64, bg color.NRGBA) *rasterCanvas {
	img := image.NewRGBA(image.Rect(0, 0, int(math.Ceil(float64(w)*scale)), int(math.Ceil(float64(h)*scale))))
	draw.Draw(img, img.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	return &rasterCanvas{img: img, scale: scale}
}

func (r *rasterCanvas) fill(ps []pt, c color.NRGBA) {
	if len(ps) < 3 {
		return
	}
	// a rasteriser over the shape's bounds only
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range ps {
		x0, y0 = math.Min(x0, p.x*r.scale), math.Min(y0, p.y*r.scale)
		x1, y1 = math.Max(x1, p.x*r.scale), math.Max(y1, p.y*r.scale)
	}
	box := image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1))+1, int(math.Ceil(y1))+1).Intersect(r.img.Bounds())
	if box.Empty() {
		return
	}
	if r.z == nil {
		r.z = vector.NewRasterizer(box.Dx(), box.Dy())
	} else {
		r.z.Reset(box.Dx(), box.Dy())
	}
	z := r.z
	z.DrawOp = draw.Over
	ox, oy := float64(box.Min.X), float64(box.Min.Y)
	z.MoveTo(float32(ps[0].x*r.scale-ox), float32(ps[0].y*r.scale-oy))
	for _, p := range ps[1:] {
		z.LineTo(float32(p.x*r.scale-ox), float32(p.y*r.scale-oy))
	}
	z.ClosePath()
	z.Draw(r.img, box, image.NewUniform(c), image.Point{})
}

func (r *rasterCanvas) rect(x, y, w, h float64, c color.NRGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	r.fill([]pt{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}, c)
}

func (r *rasterCanvas) poly(ps []pt, c color.NRGBA) { r.fill(ps, c) }

// line strokes each segment as a quad and each joint as a small disc.
func (r *rasterCanvas) line(ps []pt, c color.NRGBA, width float64) {
	h := width / 2
	for i := 1; i < len(ps); i++ {
		a, b := ps[i-1], ps[i]
		dx, dy := b.x-a.x, b.y-a.y
		l := math.Hypot(dx, dy)
		if l == 0 {
			continue
		}
		nx, ny := -dy/l*h, dx/l*h
		r.fill([]pt{{a.x + nx, a.y + ny}, {b.x + nx, b.y + ny}, {b.x - nx, b.y - ny}, {a.x - nx, a.y - ny}}, c)
	}
	for _, p := range ps {
		r.fill(arc(p, h, 0, 0, 2*math.Pi), c)
	}
}

func (r *rasterCanvas) text(x, y float64, t string, size float64, c color.NRGBA, a anchor, bold bool) {
	fc := face(size*r.scale, bold)
	w := float64(font.MeasureString(fc, t)) / 64
	px := x * r.scale
	switch a {
	case middle:
		px -= w / 2
	case end:
		px -= w
	}
	d := font.Drawer{Dst: r.img, Src: image.NewUniform(c), Face: fc, Dot: fixed.Point26_6{X: fixed.Int26_6(px * 64), Y: fixed.Int26_6(y * r.scale * 64)}}
	d.DrawString(t)
}

// arc gives the points of a ring's sector from a0 to a1 (radians, clockwise
// from twelve o'clock): a pie slice when inner is 0.
func arc(c pt, outer, inner, a0, a1 float64) []pt {
	n := max(int(math.Ceil((a1-a0)/(math.Pi/48))), 2)
	var ps []pt
	for i := 0; i <= n; i++ {
		a := a0 + (a1-a0)*float64(i)/float64(n)
		ps = append(ps, pt{c.x + outer*math.Sin(a), c.y - outer*math.Cos(a)})
	}
	if inner <= 0 {
		if a1-a0 < 2*math.Pi-1e-9 {
			ps = append(ps, c)
		}
		return ps
	}
	for i := n; i >= 0; i-- {
		a := a0 + (a1-a0)*float64(i)/float64(n)
		ps = append(ps, pt{c.x + inner*math.Sin(a), c.y - inner*math.Cos(a)})
	}
	return ps
}
