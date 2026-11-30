package text

import (
	"fmt"
	"math"
	"strings"
)

// Science for the sci-fi writer (forge 35f-4): distances, travel times,
// light delay and a small catalogue of nearby stars, so plausibility
// checks never ask a model to do arithmetic.

// Physical constants.
const (
	LightSpeedKmS       = 299792.458
	SecondsPerYear      = 365.25 * 86400
	KmPerLightYear      = LightSpeedKmS * SecondsPerYear
	KmPerAU             = 149597870.7
	LightYearsPerParsec = 3.26156
	StandardGravity     = 9.80665 // m/s²
)

// distanceUnits are light-years per unit.
var distanceUnits = map[string]float64{
	"ly": 1, "lightyear": 1, "lightyears": 1, "light-year": 1, "light-years": 1, "light year": 1, "light years": 1,
	"pc": LightYearsPerParsec, "parsec": LightYearsPerParsec, "parsecs": LightYearsPerParsec,
	"au": KmPerAU / KmPerLightYear,
	"km": 1 / KmPerLightYear, "kilometre": 1 / KmPerLightYear, "kilometres": 1 / KmPerLightYear, "kilometer": 1 / KmPerLightYear, "kilometers": 1 / KmPerLightYear,
	"mi": 1.609344 / KmPerLightYear, "mile": 1.609344 / KmPerLightYear, "miles": 1.609344 / KmPerLightYear,
	"ls": 1 / SecondsPerYear, "light-second": 1 / SecondsPerYear, "light-seconds": 1 / SecondsPerYear,
	"lm": 60 / SecondsPerYear, "light-minute": 60 / SecondsPerYear, "light-minutes": 60 / SecondsPerYear,
	"lh": 3600 / SecondsPerYear, "light-hour": 3600 / SecondsPerYear, "light-hours": 3600 / SecondsPerYear,
}

// LightYears converts a distance to light-years; unit is ly when empty.
func LightYears(value float64, unit string) (float64, error) {
	u := strings.ToLower(strings.TrimSpace(unit))
	if u == "" {
		u = "ly"
	}
	f, ok := distanceUnits[u]
	if !ok {
		return 0, fmt.Errorf("unknown distance unit %q: use ly, pc, au, km, mi, ls, lm or lh", unit)
	}
	if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, fmt.Errorf("a distance is a positive number")
	}
	return value * f, nil
}

// Star is a star of the catalogue, its distance from the Sun.
type Star struct {
	Name       string   `json:"name"`
	LightYears float64  `json:"lightYears"`
	Aliases    []string `json:"aliases,omitempty"`
}

// Stars is a small catalogue of the nearest and best-known stars.
var Stars = []Star{
	{"Sun", 0, []string{"Sol"}},
	{"Proxima Centauri", 4.2465, []string{"Proxima", "Alpha Centauri C"}},
	{"Alpha Centauri", 4.37, []string{"Rigil Kentaurus", "Alpha Centauri A", "Alpha Centauri B", "Toliman"}},
	{"Barnard's Star", 5.96, []string{"Barnards Star"}},
	{"Luhman 16", 6.5, nil},
	{"Wolf 359", 7.86, nil},
	{"Lalande 21185", 8.31, nil},
	{"Sirius", 8.6, []string{"Sirius A", "Alpha Canis Majoris"}},
	{"Ross 154", 9.69, nil},
	{"Epsilon Eridani", 10.47, []string{"Ran"}},
	{"Lacaille 9352", 10.72, nil},
	{"Ross 128", 11.0, nil},
	{"61 Cygni", 11.4, nil},
	{"Procyon", 11.46, []string{"Alpha Canis Minoris"}},
	{"Epsilon Indi", 11.87, nil},
	{"Tau Ceti", 11.91, nil},
	{"Gliese 581", 20.5, nil},
	{"TRAPPIST-1", 40.7, []string{"Trappist 1"}},
	{"Vega", 25.0, []string{"Alpha Lyrae"}},
	{"Altair", 16.7, nil},
	{"Fomalhaut", 25.1, nil},
	{"Arcturus", 36.7, nil},
	{"Pollux", 33.8, nil},
	{"Aldebaran", 65.3, nil},
	{"Polaris", 433, []string{"North Star", "Pole Star"}},
	{"Betelgeuse", 548, nil},
	{"Rigel", 860, nil},
	{"Deneb", 2600, nil},
	{"Kepler-452", 1800, nil},
	{"Galactic Centre", 26000, []string{"Galactic Center", "Sagittarius A*"}},
}

func fold(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.ReplaceAll(s, "’", "'"))), " ")
}

// StarNamed finds a star of the catalogue by name or alias, ignoring case.
func StarNamed(name string) (Star, bool) {
	n := fold(name)
	for _, s := range Stars {
		if fold(s.Name) == n {
			return s, true
		}
		for _, a := range s.Aliases {
			if fold(a) == n {
				return s, true
			}
		}
	}
	return Star{}, false
}

// Between is the distance between two stars of the catalogue in
// light-years: exact when one is the Sun, else at most the sum of their
// distances and at least their difference (the catalogue keeps no
// directions), so min and max differ.
func Between(a, b string) (min, max float64, err error) {
	sa, ok := StarNamed(a)
	if !ok {
		return 0, 0, fmt.Errorf("%q is not in the star catalogue", a)
	}
	sb, ok := StarNamed(b)
	if !ok {
		return 0, 0, fmt.Errorf("%q is not in the star catalogue", b)
	}
	if sa.Name == sb.Name {
		return 0, 0, nil
	}
	return math.Abs(sa.LightYears - sb.LightYears), sa.LightYears + sb.LightYears, nil
}

// LightDelay is how long light takes to cross a distance in light-years,
// in seconds.
func LightDelay(lightYears float64) float64 {
	return lightYears * SecondsPerYear
}

// Trip is a journey's times, in days: as the outside world counts them
// and as the ship's clock does.
type Trip struct {
	Days     float64 `json:"days"`
	ShipDays float64 `json:"shipDays"`
	// LightDays is how long light takes over the distance
	LightDays float64 `json:"lightDays"`
	// TopSpeed is the highest speed reached, as a fraction of light's
	TopSpeed float64 `json:"topSpeed"`
}

// Cruise is a journey at a constant speed (a fraction of light's, below
// 1), ignoring the time spent speeding up.
func Cruise(lightYears, speedC float64) (Trip, error) {
	if speedC <= 0 || speedC >= 1 {
		return Trip{}, fmt.Errorf("a speed is a fraction of light's, more than 0 and less than 1")
	}
	years := lightYears / speedC
	return Trip{Days: years * 365.25, ShipDays: years * math.Sqrt(1-speedC*speedC) * 365.25, LightDays: lightYears * 365.25, TopSpeed: speedC}, nil
}

// Burn is a journey accelerating at a constant rate in g (1 is Earth's
// gravity) to the midpoint and decelerating after, relativistically.
func Burn(lightYears, accelG float64) (Trip, error) {
	if accelG <= 0 {
		return Trip{}, fmt.Errorf("an acceleration is more than 0 g")
	}
	c := LightSpeedKmS * 1000
	a := accelG * StandardGravity
	half := lightYears * KmPerLightYear * 1000 / 2
	t := math.Sqrt(math.Pow(half/c, 2) + 2*half/a)
	tau := c / a * math.Acosh(1+a*half/(c*c))
	v := a * t / math.Sqrt(1+math.Pow(a*t/c, 2)) / c
	return Trip{Days: 2 * t / 86400, ShipDays: 2 * tau / 86400, LightDays: lightYears * 365.25, TopSpeed: v}, nil
}

// Duration says a number of days readably: seconds, minutes, hours, days
// or years.
func Duration(days float64) string {
	s := days * 86400
	switch {
	case s < 90:
		return plural(math.Round(s*10)/10, "second")
	case s < 5400:
		return plural(math.Round(s/6)/10, "minute")
	case days < 2:
		return plural(math.Round(s/360)/10, "hour")
	case days < 730:
		return plural(math.Round(days*10)/10, "day")
	default:
		return plural(math.Round(days/36.525)/10, "year")
	}
}

func plural(n float64, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%s %ss", trimFloat(n), unit)
}

func trimFloat(n float64) string {
	s := fmt.Sprintf("%.1f", n)
	return strings.TrimSuffix(s, ".0")
}

// Claim is one thing a chapter says happens across a distance, as a
// plausibility check extracts it: a journey taking Days, or a message
// answered within Days (Kind "message").
type Claim struct {
	Kind     string  `json:"kind"` // journey or message
	Quote    string  `json:"quote"`
	Distance float64 `json:"distance,omitempty"`
	Unit     string  `json:"unit,omitempty"`
	From     string  `json:"from,omitempty"` // stars, when the distance is not given
	To       string  `json:"to,omitempty"`
	Days     float64 `json:"days"`
	// SpeedC is the drive's top speed in the setting, a fraction of
	// light's; 0 when the bible does not say
	SpeedC float64 `json:"speedC,omitempty"`
	// FasterThanLight is what the bible says of travel (a journey) or
	// messages (a message) faster than light: yes, no or unknown
	FasterThanLight string `json:"fasterThanLight,omitempty"`
}

// Plausibility is a finding of Plausible.
type Plausibility struct {
	Quote    string `json:"quote"`
	Message  string `json:"message"`
	Severity string `json:"severity"`
}

// Hardness levels: soft checks only the book's own rules, medium also
// light's speed where the book is silent, hard real physics throughout.
const (
	HardnessSoft   = "soft"
	HardnessMedium = "medium"
	HardnessHard   = "hard"
)

// Plausible checks claims against light's speed and the setting's drives,
// computing what the book's times should be. Soft (the default when
// empty) finds only what the bible's own rules forbid; medium also holds
// a book that says nothing of faster-than-light travel to light's speed;
// hard holds every claim to it unless the bible allows faster.
func Plausible(claims []Claim, hardness string) []Plausibility {
	h := strings.ToLower(strings.TrimSpace(hardness))
	if h == "" {
		h = HardnessSoft
	}
	var out []Plausibility
	for _, c := range claims {
		if strings.TrimSpace(c.Quote) == "" || c.Days < 0 {
			continue
		}
		ly, approx, ok := claimDistance(c)
		if !ok || ly <= 0 {
			continue
		}
		ftl := strings.ToLower(strings.TrimSpace(c.FasterThanLight))
		held := ftl == "no" || (ftl != "yes" && h != HardnessSoft)
		where := Duration(ly*365.25) + " at light's speed"
		switch strings.ToLower(c.Kind) {
		case "message":
			delay := LightDelay(ly)
			if held && c.Days*86400 < 2*delay {
				rule := "the setting has no faster-than-light messages"
				if ftl != "no" {
					rule = "the book does not say messages go faster than light"
				}
				out = append(out, Plausibility{Quote: c.Quote, Severity: severity(ftl), Message: fmt.Sprintf("The answer comes back in %s, but a message takes %s each way over %s (%s), so a reply takes at least %s.", Duration(c.Days), Duration(delay/86400), distanceText(ly, approx), rule, Duration(2*delay/86400))})
			}
		default:
			if held && c.Days < ly*365.25 {
				rule := "the setting has no faster-than-light drive"
				if ftl != "no" {
					rule = "the book does not say its drives go faster than light"
				}
				out = append(out, Plausibility{Quote: c.Quote, Severity: severity(ftl), Message: fmt.Sprintf("The journey takes %s, but %s is %s (%s).", Duration(c.Days), distanceText(ly, approx), where, rule)})
				continue
			}
			if ftl != "yes" && c.SpeedC > 0 && c.SpeedC < 1 {
				if t, err := Cruise(ly, c.SpeedC); err == nil && c.Days < t.Days*0.95 {
					out = append(out, Plausibility{Quote: c.Quote, Severity: "warning", Message: fmt.Sprintf("The journey takes %s, but at the drive's top speed of %g c, %s takes %s (%s on board).", Duration(c.Days), c.SpeedC, distanceText(ly, approx), Duration(t.Days), Duration(t.ShipDays))})
				}
			}
		}
	}
	return out
}

func severity(ftl string) string {
	if ftl == "no" {
		return "error"
	}
	return "warning"
}

func claimDistance(c Claim) (ly float64, approx, ok bool) {
	if c.Distance > 0 {
		v, err := LightYears(c.Distance, c.Unit)
		return v, false, err == nil
	}
	if c.From != "" && c.To != "" {
		min, max, err := Between(c.From, c.To)
		if err != nil {
			return 0, false, false
		}
		return min, min != max, true
	}
	return 0, false, false
}

func distanceText(ly float64, approx bool) string {
	var s string
	switch {
	case ly >= 0.1:
		s = trimFloat(math.Round(ly*100)/100) + " light-years"
	case ly*KmPerLightYear/KmPerAU >= 0.1:
		s = trimFloat(math.Round(ly*KmPerLightYear/KmPerAU*10)/10) + " AU"
	default:
		s = fmt.Sprintf("%.0f km", ly*KmPerLightYear)
	}
	if approx {
		return "at least " + s
	}
	return s
}
