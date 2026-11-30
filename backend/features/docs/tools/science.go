package docstools

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/text"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// The sci-fi writer's science tools (forge 35f-4), so the model never does
// the arithmetic itself.
const (
	TravelTimeID = "science.travelTime"
	LightDelayID = "science.lightDelay"
)

type scienceArgs struct {
	Distance     float64
	Unit         string
	From         string
	To           string
	Speed        float64
	Acceleration float64
}

func (a scienceArgs) lightYears() (ly float64, approx bool, err error) {
	if a.Distance > 0 {
		ly, err = text.LightYears(a.Distance, a.Unit)
		return ly, false, err
	}
	if a.From == "" || a.To == "" {
		return 0, false, errors.New("give a distance with its unit, or two catalogue stars in from and to")
	}
	min, max, err := text.Between(a.From, a.To)
	return min, min != max, err
}

const distanceSchema = `"distance":{"type":"number","exclusiveMinimum":0,"description":"How far, in unit"},"unit":{"type":"string","enum":["ly","pc","au","km","mi","ls","lm","lh"],"description":"The distance's unit; ly when left out"},"from":{"type":"string","description":"A star of the catalogue (Sun, Proxima Centauri, Alpha Centauri, Barnard's Star, Sirius, Tau Ceti, Epsilon Eridani, TRAPPIST-1, Vega…), when no distance is given"},"to":{"type":"string","description":"The other star"}`

func contributeScience(reg *extensions.Registry) {
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: TravelTimeID, Order: 1290, Source: source},
		Title:       "Travel time",
		Description: "Works out how long a journey takes, for a science fiction story: at a constant speed (a fraction of light's) or accelerating at a constant g to the midpoint and decelerating after, relativistically; gives the days as the outside world counts them, on the ship's clock, and for light. Between two catalogue stars other than the Sun the distance is the least it can be. Never work such times out yourself: call this.",
		Input:       json.RawMessage(`{"type":"object","properties":{` + distanceSchema + `,"speed":{"type":"number","exclusiveMinimum":0,"exclusiveMaximum":1,"description":"A constant speed, a fraction of light's"},"acceleration":{"type":"number","exclusiveMinimum":0,"description":"A constant acceleration in g"}}}`),
		Effect:      tools.EffectNone,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[scienceArgs](call)
			if err != nil {
				return tools.Result{}, err
			}
			ly, approx, err := a.lightYears()
			if err != nil {
				return tools.Result{}, err
			}
			var trip text.Trip
			switch {
			case a.Acceleration > 0:
				trip, err = text.Burn(ly, a.Acceleration)
			case a.Speed > 0:
				trip, err = text.Cruise(ly, a.Speed)
			default:
				err = errors.New("give a speed or an acceleration")
			}
			if err != nil {
				return tools.Result{}, err
			}
			said := fmt.Sprintf("%s (%s on board; light takes %s)", text.Duration(trip.Days), text.Duration(trip.ShipDays), text.Duration(trip.LightDays))
			return tools.Result{Content: map[string]any{"lightYears": ly, "atLeast": approx, "days": trip.Days, "shipDays": trip.ShipDays, "lightDays": trip.LightDays, "topSpeed": trip.TopSpeed, "text": said},
				Summary: "Travel time: " + said}, nil
		},
	})
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: LightDelayID, Order: 1291, Source: source},
		Title:       "Light delay",
		Description: "Works out how long light, and so any message without a faster-than-light link, takes one way over a distance, for a science fiction story. Never work it out yourself: call this.",
		Input:       json.RawMessage(`{"type":"object","properties":{` + distanceSchema + `}}`),
		Effect:      tools.EffectNone,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[scienceArgs](call)
			if err != nil {
				return tools.Result{}, err
			}
			ly, approx, err := a.lightYears()
			if err != nil {
				return tools.Result{}, err
			}
			s := text.LightDelay(ly)
			said := text.Duration(s / 86400)
			if approx {
				said = "at least " + said
			}
			return tools.Result{Content: map[string]any{"lightYears": ly, "atLeast": approx, "seconds": s, "text": said}, Summary: "Light delay: " + said + " one way"}, nil
		},
	})
}
