package operator

import (
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
)

func points(values ...float64) []figures.Point {
	out := make([]figures.Point, len(values))
	for i, v := range values {
		out[i] = figures.Point{float64(60 * i), v}
	}
	return out
}

func TestJumpAndPeak(t *testing.T) {
	at, was, is, ok := jump(points(1, 1.2, 0.9, 1, 1.1, 9, 10, 9.5, 10, 9.8))
	if !ok || at != 300 || was > 1.1 || is < 9 {
		t.Errorf("a step: at %v from %v to %v, %v", at, was, is, ok)
	}
	for name, p := range map[string][]figures.Point{
		"noise":    points(5, 9, 4, 8, 5, 9, 4, 8, 6, 9),
		"flat":     points(3, 3, 3, 3, 3, 3, 3, 3, 3),
		"a bump":   points(1, 1, 1, 1, 9, 10, 9, 1, 1, 1, 1, 1),
		"too few":  points(1, 1, 9, 9),
		"all zero": points(0, 0, 0, 0, 0, 0, 0, 0, 0, 0),
	} {
		if at, was, is, ok := jump(p); ok {
			t.Errorf("%s: told as a jump at %v from %v to %v", name, at, was, is)
		}
		if _, _, _, ok := peak(p); ok != (name == "a bump") {
			t.Errorf("%s: a peak: %v", name, ok)
		}
	}
	if from, to, _, _ := peak(points(1, 1, 1, 1, 9, 10, 9, 1, 1, 1, 1, 1)); from != 240 || to != 360 {
		t.Errorf("the peak is from %v to %v", from, to)
	}
}

func TestSpells(t *testing.T) {
	p := points(0, 5, 6, 0, 0, 0, 0, 7, 8, 9)
	got := spells(append(p[:0:0], p...), time.Minute)
	if len(got) != 2 || got[0] != [2]float64{60, 120} || got[1] != [2]float64{420, 540} {
		t.Errorf("spells %v", got)
	}
}
