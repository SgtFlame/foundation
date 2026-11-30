package textnodes

import (
	"encoding/json"
	"fmt"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/text"
)

// The sci-fi writer's science nodes (forge 35f-4): deterministic, no model.
const (
	TravelTimeID   = "text.travelTime"
	LightDelayID   = "text.lightDelay"
	PlausibilityID = "text.plausibility"
)

// distance reads a distance from the distance and unit pins, or from the
// stars named in from and to.
func distance(in cognition.Values) (ly float64, approx bool, err error) {
	d, _ := cognition.Get[float64](in, "distance")
	unit, _ := cognition.Get[string](in, "unit")
	if d > 0 {
		ly, err = text.LightYears(d, unit)
		return ly, false, err
	}
	from, _ := cognition.Get[string](in, "from")
	to, _ := cognition.Get[string](in, "to")
	if from == "" || to == "" {
		return 0, false, fmt.Errorf("give a distance, or the stars it is from and to")
	}
	min, max, err := text.Between(from, to)
	return min, min != max, err
}

func contributeScience(reg *extensions.Registry) {
	distancePins := []cognition.Pin{
		{ID: "distance", Name: "Distance", Type: "number", Optional: true, Description: "How far, in Unit"},
		{ID: "unit", Name: "Unit", Type: "string", Optional: true, Description: "ly (the default), pc, au, km, mi, ls, lm or lh"},
		{ID: "from", Name: "From", Type: "string", Optional: true, Description: "A star of the catalogue (Sun, Proxima Centauri, Sirius…), when no distance is given"},
		{ID: "to", Name: "To", Type: "string", Optional: true, Description: "The other star"},
	}
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: TravelTimeID, Source: source, Order: 481}, Title: "Travel time", Category: "Text",
		Description: "How long a journey takes, without a model: at a constant Speed (a fraction of light's), or accelerating at Acceleration g to the midpoint and decelerating after, relativistically; in days as the outside world counts them and on the ship's clock, with the light time over the distance. A distance between two catalogue stars other than the Sun is the shortest it can be (the catalogue keeps no directions). Fails when neither a speed nor an acceleration is given, or the distance is unknown.",
		Example:     "Travel time from Sun to Proxima Centauri at Acceleration 1, for a plausibility comment",
		Tags:        []string{"writing", "science fiction", "physics", "travel", "relativity"},
		Sample:      cognition.Values{"days": 2160.0, "shipDays": 1290.0, "lightDays": 1551.0, "topSpeed": 0.95, "text": "5.9 years (3.5 years on board)"},
		Pins: cognition.Pins{
			In: append(append([]cognition.Pin{cognition.ExecPin(cognition.Then, "Then")}, distancePins...),
				cognition.Pin{ID: "speed", Name: "Speed", Type: "number", Optional: true, Description: "A constant speed, a fraction of light's (0.1 is a tenth)"},
				cognition.Pin{ID: "acceleration", Name: "Acceleration", Type: "number", Optional: true, Description: "A constant acceleration in g, flipping at the midpoint"}),
			Out: []cognition.Pin{
				cognition.ExecPin(cognition.Then, "Then"), cognition.ExecPin("failed", "Failed"),
				cognition.DataPin("days", "Days", "number", "The journey's days as the outside world counts them"),
				cognition.DataPin("shipDays", "Ship days", "number", "Its days on the ship's clock"),
				cognition.DataPin("lightDays", "Light days", "number", "How long light takes over the distance, in days"),
				cognition.DataPin("topSpeed", "Top speed", "number", "The highest speed reached, a fraction of light's"),
				cognition.DataPin("text", "Text", "string", "The times said readably"),
				cognition.DataPin("error", "Error", "string", "Why it could not be worked out"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			fail := func(err error) (cognition.Values, string, error) {
				return cognition.Values{"error": err.Error()}, "failed", nil
			}
			ly, _, err := distance(in)
			if err != nil {
				return fail(err)
			}
			speed, _ := cognition.Get[float64](in, "speed")
			accel, _ := cognition.Get[float64](in, "acceleration")
			var trip text.Trip
			switch {
			case accel > 0:
				trip, err = text.Burn(ly, accel)
			case speed > 0:
				trip, err = text.Cruise(ly, speed)
			default:
				err = fmt.Errorf("give a speed or an acceleration")
			}
			if err != nil {
				return fail(err)
			}
			return cognition.Values{"days": trip.Days, "shipDays": trip.ShipDays, "lightDays": trip.LightDays, "topSpeed": trip.TopSpeed,
				"text": text.Duration(trip.Days) + " (" + text.Duration(trip.ShipDays) + " on board)"}, cognition.Then, nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: LightDelayID, Source: source, Order: 482}, Title: "Light delay", Category: "Text",
		Description: "How long light, and so any message without a faster-than-light link, takes over a distance, without a model: in seconds and said readably. Gives 0 when the distance is unknown.",
		Example:     "Light delay over 1.5 au, to say how long a call from Mars waits for its answer",
		Tags:        []string{"writing", "science fiction", "physics", "light", "communication"},
		Sample:      cognition.Values{"seconds": 748.0, "text": "12.5 minutes", "lightYears": 0.0000237},
		Pins: cognition.Pins{
			In: distancePins,
			Out: []cognition.Pin{
				cognition.DataPin("seconds", "Seconds", "number", "One way, in seconds"),
				cognition.DataPin("text", "Text", "string", "One way, said readably"),
				cognition.DataPin("lightYears", "Light-years", "number", "The distance in light-years"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			ly, _, err := distance(in)
			if err != nil {
				return cognition.Values{"seconds": 0.0, "text": "", "lightYears": 0.0}, "", nil
			}
			s := text.LightDelay(ly)
			return cognition.Values{"seconds": s, "text": text.Duration(s / 86400), "lightYears": ly}, "", nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: PlausibilityID, Source: source, Order: 483}, Title: "Plausibility", Category: "Text",
		Description: "Checks what a chapter claims happens across a distance against light's speed and the setting's drives, without a model, working the times out: a journey (kind journey) taking days, or a message (kind message) answered within days, each with its distance (or catalogue stars from and to), the drive's top speed (speedC) and what the bible says of faster-than-light travel or messages (fasterThanLight yes, no or unknown). Hardness soft (the default) finds only what the book's own rules forbid, medium also holds a book silent on faster-than-light to light's speed, hard holds everything to it unless the bible allows faster. A sci-fi continuity check's model extracts the claims; this node does the arithmetic.",
		Example:     "Plausibility of the claims a model extracted from a chapter, with the project's hardness, returned as the check's findings",
		Tags:        []string{"writing", "science fiction", "physics", "check", "continuity"},
		Sample:      cognition.Values{"findings": []any{map[string]any{"quote": "a week later they docked at Proxima", "message": "The journey takes 7 days, but 4.25 light-years is 4.2 years at light's speed (the setting has no faster-than-light drive).", "severity": "error"}}},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "claims", Name: "Claims", Type: "json", Optional: true, Description: "[{kind, quote, distance, unit, from, to, days, speedC, fasterThanLight}]"},
				{ID: "hardness", Name: "Hardness", Type: "string", Optional: true, Description: "soft, medium or hard; soft when empty"},
			},
			Out: []cognition.Pin{cognition.DataPin("findings", "Findings", "json", "[{quote, message, severity}], a continuity check's findings")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var claims []text.Claim
			if raw, err := json.Marshal(in["claims"]); err == nil {
				var all []json.RawMessage
				_ = json.Unmarshal(raw, &all)
				for _, r := range all {
					var c text.Claim
					if json.Unmarshal(r, &c) == nil {
						claims = append(claims, c)
					}
				}
			}
			hardness, _ := cognition.Get[string](in, "hardness")
			findings, err := plain(text.Plausible(claims, hardness))
			if err != nil {
				return nil, "", err
			}
			return cognition.Values{"findings": findings}, "", nil
		},
	})
}
