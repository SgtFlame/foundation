// Package dashboardsmode holds the 📊 Report Builder chat mode (forge
// 48b-2a): an editable built-in mode graph that builds dashboards from a
// sentence, explains their numbers by the records behind them and
// schedules them as reports, through the dashboards library app's tools.
package dashboardsmode

import (
	_ "embed"
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// ModeID is the Report Builder's mode id and its graph's.
const ModeID = "dashReportBuilder"

// Kinds are the editors the Report Builder is chosen in: the Dashboards
// app's tabs. It is offered everywhere else.
var Kinds = []string{"app:dashboardsapp:*", "app:dashboards:*"}

//go:embed reportbuilder.json
var graphJSON []byte

// Graph is the Report Builder's built-in graph.
func Graph() cognition.Graph {
	var g cognition.Graph
	if err := json.Unmarshal(graphJSON, &g); err != nil {
		panic("dashboardsmode: reportbuilder.json: " + err.Error()) // embedded, so a test catches it
	}
	return g
}

// Contribute registers the Report Builder's graph and its chat mode.
func Contribute(reg *extensions.Registry) {
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: ModeID, Order: 721, Source: "dashboards"}, Graph: Graph(), Editable: true})
	conversation.Modes.Register(reg, conversation.ModeEntry{Descriptor: extensions.Descriptor{ID: ModeID, Order: 721, Source: "dashboards"},
		Label: "Report Builder", Icon: "📊", GraphRef: ModeID, Focus: &conversation.Focus{Kinds: Kinds, OfferIn: []string{"*"}},
		Purpose: "Builds dashboards of live charts from a sentence, explains a number by the records behind it, and sends a dashboard by mail or to a channel on a schedule."})
}
