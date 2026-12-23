package chart

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
)

var symbols = map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥", "CAD": "CA$", "AUD": "A$", "INR": "₹", "CNY": "CN¥", "BRL": "R$", "MXN": "MX$"}

// units are the formats that monitoring's figures come in (forge 72c-2).
var units = []string{figures.Count, figures.Rate, figures.Seconds, figures.Bytes, figures.ByteSec, figures.Share, figures.Dollars}

// Format writes a value as the browser's formatValue does, in English:
// money with its currency (whole above 1000), percent of a fraction,
// duration of seconds, else up to two decimals; thousands separated.
func Format(v float64, format, currency string) string {
	switch format {
	case "money":
		digits := 2
		if math.Abs(v) >= 1000 {
			digits = 0
		}
		return money(grouped(v, digits, digits), currency)
	case "percent":
		return grouped(v*100, 0, 1) + "%"
	case "duration":
		return duration(v)
	}
	if slices.Contains(units, format) {
		return figures.Say(v, format)
	}
	return grouped(v, 0, 2)
}

// Compact writes an axis tick: 1.2K, 3.5M, with the format's sign or unit.
func Compact(v float64, format, currency string) string {
	if slices.Contains(units, format) {
		return figures.Say(v, format)
	}
	if format == "duration" || format == "percent" || math.Abs(v) < 10000 {
		if format == "money" {
			return money(grouped(v, 0, 0), currency)
		}
		return Format(v, format, currency)
	}
	n, unit := v, ""
	for _, u := range []struct {
		d float64
		s string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if math.Abs(v) >= u.d {
			n, unit = v/u.d, u.s
			break
		}
	}
	s := grouped(n, 0, 1) + unit
	if format == "money" {
		return money(s, currency)
	}
	return s
}

func money(s, currency string) string {
	if currency == "" {
		currency = "USD"
	}
	sym, ok := symbols[strings.ToUpper(currency)]
	if !ok {
		sym = strings.ToUpper(currency) + " "
	}
	if strings.HasPrefix(s, "-") {
		return "-" + sym + s[1:]
	}
	return sym + s
}

// grouped writes v with between least and most decimals, trailing zeros
// past least trimmed, and commas between thousands.
func grouped(v float64, least, most int) string {
	s := strconv.FormatFloat(v, 'f', most, 64)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	for len(frac) > least && strings.HasSuffix(frac, "0") {
		frac = frac[:len(frac)-1]
	}
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := b.String()
	if frac != "" {
		out += "." + frac
	}
	if neg && strings.Trim(out, "0.,") != "" {
		out = "-" + out
	}
	return out
}

func duration(seconds float64) string {
	s := int64(math.Round(math.Abs(seconds)))
	sign := ""
	if seconds < 0 && s > 0 {
		sign = "-"
	}
	trim := func(t, suffix string) string { return strings.TrimSuffix(t, suffix) }
	switch {
	case s < 60:
		return fmt.Sprintf("%s%ds", sign, s)
	case s < 3600:
		return trim(fmt.Sprintf("%s%dm %ds", sign, s/60, s%60), " 0s")
	case s < 86400:
		return trim(fmt.Sprintf("%s%dh %dm", sign, s/3600, (s%3600)/60), " 0m")
	}
	return trim(fmt.Sprintf("%s%dd %dh", sign, s/86400, (s%86400)/3600), " 0h")
}

// niceScale gives axis ticks from lo to hi: about five, at 1, 2 or 5 times
// a power of ten.
func niceScale(lo, hi float64) (from, to, step float64) {
	if hi <= lo {
		hi = lo + 1
	}
	raw := (hi - lo) / 5
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step = mag
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	return math.Floor(lo/step) * step, math.Ceil(hi/step) * step, step
}
