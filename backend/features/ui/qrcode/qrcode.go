// Package qrcode draws QR codes as SVG (forge 45e-2), for the QR code node
// and for features that share links, such as Forms' Share dialog.
package qrcode

import (
	"encoding/base64"
	"fmt"
	"strings"

	"rsc.io/qr"
)

// SVG draws text as a QR code in SVG: black modules on white with a
// four-module quiet zone, sized by the viewBox so it scales crisply. level is
// L, M, Q or H (M when empty).
func SVG(text, level string) (string, int, error) {
	l := qr.M
	switch strings.ToUpper(level) {
	case "L":
		l = qr.L
	case "Q":
		l = qr.Q
	case "H":
		l = qr.H
	}
	c, err := qr.Encode(text, l)
	if err != nil {
		return "", 0, err
	}
	const quiet = 4
	n := c.Size + 2*quiet
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n, n, n)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; {
			if !c.Black(x, y) {
				x++
				continue
			}
			run := 1
			for x+run < c.Size && c.Black(x+run, y) {
				run++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", x+quiet, y+quiet, run, run)
			x += run
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), c.Size, nil
}

// DataURL is an SVG as a data:image/svg+xml;base64 URL.
func DataURL(svg string) string {
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}
