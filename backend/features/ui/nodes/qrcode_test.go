package uinodes

import (
	"strings"
	"testing"
)

func TestQRSVG(t *testing.T) {
	svg, size, err := QRSVG("https://axiom.example/f/abc123", "")
	if err != nil {
		t.Fatal(err)
	}
	// a short link fits version 3 at level M: 29 modules a side, 37 with the quiet zone
	if size != 29 || !strings.HasPrefix(svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 37 37"`) || !strings.HasSuffix(svg, `"/></svg>`) {
		t.Fatalf("size %d svg %.120s", size, svg)
	}
	// the three finder patterns: a 7-module run at the top left, inside the quiet zone
	if !strings.Contains(svg, "M4 4h7v1h-7z") {
		t.Fatalf("no top-left finder in %.200s", svg)
	}
	h, _, _ := QRSVG("https://axiom.example/f/abc123", "H")
	if len(h) <= len(svg) {
		t.Fatal("level H should draw a larger code")
	}
	if _, _, err := QRSVG(strings.Repeat("x", 4000), "H"); err == nil {
		t.Fatal("4000 bytes at level H should not fit")
	}
}
