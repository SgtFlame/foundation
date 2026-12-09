package chart

import (
	"bytes"
	"context"
	"encoding/xml"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if ChildRequested() {
		ServeChild()
		return
	}
	os.Exit(m.Run())
}

func sample(kind string) Chart {
	groups := []Group{
		{Key: "lead", Label: "Lead", Values: map[string]any{"count": 12.0, "sum_amount": "48000.00"}},
		{Key: "qualified", Label: "Qualified", Values: map[string]any{"count": 8.0, "sum_amount": "61000.50"}},
		{Key: "proposal", Label: "Proposal <sent>", Values: map[string]any{"count": 5.0, "sum_amount": "39000"}},
		{Key: "won", Label: "Won", Values: map[string]any{"count": 3.0, "sum_amount": "27500"}},
	}
	return FromGroups(kind, "Pipeline by stage", groups, []Measure{{Op: "sum", Field: "amount"}, {Op: "count"}}, "money", "USD")
}

func TestFromGroups(t *testing.T) {
	c := sample("bar")
	if len(c.X) != 4 || c.X[2] != "Proposal <sent>" || len(c.Series) != 2 {
		t.Fatalf("chart %+v", c)
	}
	if c.Series[0].Label != "Sum of amount" || c.Series[0].Values[1] != 61000.5 || c.Series[1].Values[0] != 12 {
		t.Fatalf("series %+v", c.Series)
	}
	c2, err := FromJSON("pie", "", []any{map[string]any{"key": nil, "label": "None", "values": map[string]any{"count": 2}}}, map[string]any{"format": "percent"})
	if err != nil || c2.Format != "percent" || c2.Series[0].Label != "Count" || c2.Series[0].Values[0] != 2 {
		t.Fatalf("from json %+v %v", c2, err)
	}
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		v                float64
		format, currency string
		want             string
	}{
		{1234567.891, "", "", "1,234,567.89"},
		{0.5, "", "", "0.5"},
		{-42, "", "", "-42"},
		{48000, "money", "USD", "$48,000"},
		{12.5, "money", "EUR", "€12.50"},
		{-1500, "money", "CHF", "-CHF 1,500"},
		{0.256, "percent", "", "25.6%"},
		{3725, "duration", "", "1h 2m"},
		{59, "duration", "", "59s"},
	} {
		if got := Format(c.v, c.format, c.currency); got != c.want {
			t.Errorf("Format(%v, %q, %q) = %q, want %q", c.v, c.format, c.currency, got, c.want)
		}
	}
	if got := Compact(1260000, "money", "USD"); got != "$1.3M" {
		t.Errorf("compact %q", got)
	}
	if got := Compact(48000, "", ""); got != "48K" {
		t.Errorf("compact %q", got)
	}
}

// Every kind draws a well-formed SVG and a PNG of the scaled size, light
// and dark, empty too; text is escaped.
func TestDraw(t *testing.T) {
	dir := os.Getenv("CHART_SAMPLES") // write the images to look at them
	for _, kind := range Kinds {
		for _, dark := range []bool{false, true} {
			c := sample(kind)
			c.Dark = dark
			svg := SVG(c)
			if err := xml.Unmarshal(svg, new(struct{})); err != nil {
				t.Fatalf("%s svg: %v\n%s", kind, err, svg)
			}
			if kind != "stat" && kind != "pie" && kind != "funnel" && !bytes.Contains(svg, []byte("Proposal &lt;sent&gt;")) && kind != "table" {
				t.Errorf("%s: label not escaped in\n%s", kind, svg)
			}
			b, err := PNG(c)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(b))
			if err != nil || img.Bounds().Dx() != 1600 || img.Bounds().Dy() != 800 {
				t.Fatalf("%s png: %v %v", kind, err, img.Bounds())
			}
			if dir != "" {
				name := kind
				if dark {
					name += "-dark"
				}
				_ = os.WriteFile(filepath.Join(dir, name+".png"), b, 0o644)
				_ = os.WriteFile(filepath.Join(dir, name+".svg"), svg, 0o644)
			}
		}
		empty := Chart{Kind: kind, Title: "Nothing"}
		if svg := string(SVG(empty)); !strings.Contains(svg, "No data") && !strings.Contains(svg, "—") {
			t.Errorf("%s empty: %s", kind, svg)
		}
	}
}

// Many series fold into Other; many points still draw.
func TestLimits(t *testing.T) {
	c := Chart{Kind: "line", Width: 99999, Height: 10}
	for i := 0; i < 700; i++ {
		c.X = append(c.X, strings.Repeat("x", i%40))
	}
	for i := 0; i < 12; i++ {
		c.Series = append(c.Series, Series{Label: "s", Values: []float64{float64(i)}})
	}
	n := c.normalized()
	if len(n.X) != MaxPoints || len(n.Series) != MaxSeries+1 || !n.Series[MaxSeries].Other || n.Series[MaxSeries].Values[0] != 7+8+9+10+11 || n.Width != MaxWidth || n.Height != 120 {
		t.Fatalf("normalized %d %d %v %d %d", len(n.X), len(n.Series), n.Series[MaxSeries].Values[0], n.Width, n.Height)
	}
	c.Scale = 1
	c.Width, c.Height = 800, 400
	if _, err := PNG(c); err != nil {
		t.Fatal(err)
	}
}

func TestChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Child(exe)(context.Background(), sample("bar"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
}
