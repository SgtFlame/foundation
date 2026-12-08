// Package gtmmode holds the go-to-market chat modes: the 🧭 GTM strategist
// (forge 62a-3), an editable built-in mode graph that interviews the owner
// and proposes a go-to-market plan as one draft, and the 🖋️ Content writer
// (forge 62h-1c), the content agent proposing a batch of content items,
// both through the gtm library app's tools.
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

// WriterID is the Content writer's mode id and its graph's.
const WriterID = "gtmContentWriter"

// WriterKinds are the editors the Content writer is chosen in: a plan's
// content calendar and a content item's tab. Its order is before the
// strategist's, whose app:gtmapp:* would otherwise be chosen there first.
var WriterKinds = []string{"app:gtmapp:content", "app:gtmapp:item"}

//go:embed contentwriter.json
var writerJSON []byte

const source = "gtm"

// Graph is the strategist's built-in graph.
func Graph() cognition.Graph { return parse(strategistJSON, "strategist.json") }

// WriterGraph is the Content writer's built-in graph.
func WriterGraph() cognition.Graph { return parse(writerJSON, "contentwriter.json") }

func parse(b []byte, name string) cognition.Graph {
	var g cognition.Graph
	if err := json.Unmarshal(b, &g); err != nil {
		panic("gtmmode: " + name + ": " + err.Error()) // embedded, so a test catches it
	}
	return g
}

// Contribute registers the strategist's graph and its chat mode.
func Contribute(reg *extensions.Registry) {
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: ModeID, Order: 720, Source: source}, Graph: Graph(), Editable: true})
	conversation.Modes.Register(reg, conversation.ModeEntry{Descriptor: extensions.Descriptor{ID: ModeID, Order: 720, Source: source},
		Label: "GTM strategist", Icon: "🧭", GraphRef: ModeID, Focus: &conversation.Focus{Kinds: Kinds, OfferIn: []string{"*"}},
		Purpose: "Interviews the owner about who buys, why and how to reach them, then proposes a whole go-to-market plan as one draft to keep or take back."})
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: WriterID, Order: 719, Source: source}, Graph: WriterGraph(), Editable: true})
	conversation.Modes.Register(reg, conversation.ModeEntry{Descriptor: extensions.Descriptor{ID: WriterID, Order: 719, Source: source},
		Label: "Content writer", Icon: "🖋️", GraphRef: WriterID, Focus: &conversation.Focus{Kinds: WriterKinds, OfferIn: []string{"app:gtmapp:*", "app:gtm:*"}},
		Purpose: "Drafts posts, threads, newsletters and articles for a go-to-market plan in its voice and proposes them as a batch for a marketer to approve."})
}
