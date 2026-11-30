package text

import (
	"math"
	"strings"
	"testing"
)

// The sci-fi writer's science (forge 35f-4): units, the catalogue, trips
// and the plausibility of what a chapter claims.
func TestScience(t *testing.T) {
	if ly, err := LightYears(1, "pc"); err != nil || math.Abs(ly-3.26156) > 1e-6 {
		t.Fatalf("a parsec: %v %v", ly, err)
	}
	if _, err := LightYears(1, "furlong"); err == nil {
		t.Fatal("an unknown unit was taken")
	}
	if s, ok := StarNamed("proxima"); !ok || s.Name != "Proxima Centauri" {
		t.Fatalf("Proxima: %+v", s)
	}
	if d := LightDelay(1 / SecondsPerYear * 499); math.Abs(d-499) > 1e-6 {
		t.Fatalf("light delay: %v", d)
	}
	if au, _ := LightYears(1, "au"); math.Abs(LightDelay(au)-499) > 1 {
		t.Fatalf("the Sun's light takes about 499 s: %v", LightDelay(au))
	}
	trip, err := Cruise(4, 0.5)
	if err != nil || math.Abs(trip.Days-8*365.25) > 1e-6 || trip.ShipDays >= trip.Days {
		t.Fatalf("cruise: %+v %v", trip, err)
	}
	burn, err := Burn(4.37, 1)
	if err != nil || burn.Days/365.25 < 5.5 || burn.Days/365.25 > 6.5 || burn.ShipDays/365.25 > 4 || burn.TopSpeed >= 1 {
		t.Fatalf("a 1 g burn to Alpha Centauri takes about 6 years, 3.6 on board: %+v", burn)
	}
	if Duration(0.5) != "12 hours" || Duration(7) != "7 days" || Duration(3000) != "8.2 years" {
		t.Fatalf("durations: %s %s %s", Duration(0.5), Duration(7), Duration(3000))
	}

	claims := []Claim{
		{Kind: "journey", Quote: "a week later they docked at Proxima", From: "Sun", To: "Proxima Centauri", Days: 7, FasterThanLight: "no"},
		{Kind: "journey", Quote: "the jump took a day", Distance: 10, Unit: "ly", Days: 1, FasterThanLight: "yes"},
		{Kind: "message", Quote: "Mars answered at once", Distance: 1.5, Unit: "au", Days: 0.0001},
		{Kind: "journey", Quote: "a month to Saturn", Distance: 9, Unit: "au", Days: 30, SpeedC: 0.0001},
	}
	soft := Plausible(claims, "")
	if len(soft) != 2 || soft[0].Severity != "error" || !strings.Contains(soft[0].Message, "4.2 years") {
		t.Fatalf("soft: %+v", soft)
	}
	if !strings.Contains(soft[1].Message, "0.0001 c") {
		t.Fatalf("the drive's speed: %+v", soft[1])
	}
	hard := Plausible(claims, "hard")
	if len(hard) != 3 || !strings.Contains(hard[1].Message, "Mars") && !strings.Contains(hard[1].Quote, "Mars") || !strings.Contains(hard[1].Message, "minutes") {
		t.Fatalf("hard: %+v", hard)
	}
}
