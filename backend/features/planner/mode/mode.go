// Package plannermode contributes the 🗓️ Planner chat mode (forge 46e): an
// editable built-in mode graph that plans a person's time and tasks with
// the Calendar and Tasks apps' tools. Its prompt and tool list live in the
// graph, never here.
package plannermode

import (
	_ "embed"
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// ID is the Planner mode's id in chat.modes and its graph's.
const ID = "plannerMode"

// Kinds are the editors the Planner is chosen in: the Tasks and Calendar
// apps' tabs; it is offered everywhere.
var Kinds = []string{"app:taskboard:*", "app:agenda:*"}

//go:embed plannerMode.json
var graphJSON []byte

const source = "planner"

// Graph is the mode's built-in graph.
func Graph() cognition.Graph {
	var g cognition.Graph
	if err := json.Unmarshal(graphJSON, &g); err != nil {
		panic("plannermode: plannerMode.json: " + err.Error()) // embedded, so a test catches it
	}
	return g
}

// Contribute registers the mode and its graph.
func Contribute(reg *extensions.Registry) {
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: ID, Order: 720, Source: source}, Graph: Graph(), Editable: true})
	conversation.Modes.Register(reg, conversation.ModeEntry{Descriptor: extensions.Descriptor{ID: ID, Order: 720, Source: source},
		Label: "Planner", Icon: "🗓️", GraphRef: ID, Focus: &conversation.Focus{Kinds: Kinds, OfferIn: []string{"*"}},
		Purpose: "Plans my time and my tasks: what is on my plan and why, estimates, deadlines, time off, moving or pinning a block, what can slip."})
}
