// Package gtmmode is the 🧭 GTM strategist chat mode (forge 62a-3): an
// editable built-in mode graph that interviews the owner and proposes a
// go-to-market plan as one draft through the gtm library app's tools.
package gtmmode

import (
	_ "embed"
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// ModeID is the strategist's mode id and its graph's.
const ModeID = "gtmStrategist"

// Kinds are the editors the strategist is chosen in: the Go to market
// app's tabs. It is offered everywhere else.
var Kinds = []string{"app:gtmapp:*", "app:gtm:*"}

//go:embed strategist.json
var strategistJSON []byte

const source = "gtm"

// Graph is the strategist's built-in graph.
func Graph() cognition.Graph {
	var g cognition.Graph
	if err := json.Unmarshal(strategistJSON, &g); err != nil {
		panic("gtmmode: strategist.json: " + err.Error()) // embedded, so a test catches it
	}
	return g
}

// Contribute registers the strategist's graph and its chat mode.
func Contribute(reg *extensions.Registry) {
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: ModeID, Order: 720, Source: source}, Graph: Graph(), Editable: true})
	conversation.Modes.Register(reg, conversation.ModeEntry{Descriptor: extensions.Descriptor{ID: ModeID, Order: 720, Source: source},
		Label: "GTM strategist", Icon: "🧭", GraphRef: ModeID, Focus: &conversation.Focus{Kinds: Kinds, OfferIn: []string{"*"}},
		Purpose: "Interviews the owner about who buys, why and how to reach them, then proposes a whole go-to-market plan as one draft to keep or take back."})
}
