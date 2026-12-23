package operator

import (
	"embed"
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

const (
	// ModeID is the 🩺 Operator mode's id in chat.modes and its graph's.
	ModeID = "operator"
	// ExplainGraph is the job that explains an alert: On call {alert}.
	ExplainGraph = "monitoring-explainAlert"
	// ExplainerGraph is the agent it calls.
	ExplainerGraph = "monitoring-explainer"
	// SettingsID is the section that says how alerts are explained.
	SettingsID = "monitoring.explain"
)

// Kinds are the editors the mode is chosen in; it is offered everywhere to
// whoever may read the infrastructure.
var Kinds = []string{"app:monitoringapp:*"}

//go:embed operatorMode.json monitoring-explainer.json monitoring-explainAlert.json
var files embed.FS

// Graph is a built-in graph, by its file.
func Graph(file string) cognition.Graph {
	var g cognition.Graph
	raw, err := files.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &g)
	}
	if err != nil {
		panic("operator: " + file + ": " + err.Error()) // embedded, so a test catches it
	}
	return g
}

// Settings are the monitoring.explain section.
type Settings struct {
	// Urgent explains urgent alerts by themselves.
	Urgent bool   `json:"urgent"`
	Level  string `json:"level"`
}

func contributeGraphs(reg *extensions.Registry) {
	for i, f := range []string{"operatorMode.json", ExplainerGraph + ".json", ExplainGraph + ".json"} {
		g := Graph(f)
		cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: g.ID, Order: 760 + i, Source: source}, Graph: g, Editable: true})
	}
	conversation.Modes.Register(reg, conversation.ModeEntry{Descriptor: extensions.Descriptor{ID: ModeID, Order: 760, Source: source},
		Label: "Operator", Icon: "🩺", GraphRef: ModeID, Needs: "infra.read", Focus: &conversation.Focus{Kinds: Kinds, OfferIn: []string{"*"}},
		Purpose: "Says how the Axiom deployment itself is and what went wrong with it: slow or failing servers, what is behind, alerts, errors in the logs, what changed before it broke."})
	config.Sections.Register(reg, config.Section{
		Descriptor:  extensions.Descriptor{ID: SettingsID, Order: 906, Source: source},
		Title:       "Explaining alerts",
		Description: "How the assistant explains an alert on its page: what it saw in the figures, the logs and what changed, and what it thinks. It reads only; what it reads, log lines among it, is sent to the model of the level chosen.",
		Category:    []string{"System"},
		Scopes:      []string{"app"},
		Schema: json.RawMessage(`{"type":"object","properties":{
  "urgent":{"type":"boolean","title":"Explain urgent alerts by themselves","description":"An urgent alert is explained a minute after it opens, at most four an hour. Off, one is explained when somebody presses Explain"},
  "level":{"type":"string","title":"Level","ref":"ai.chat.levels#levels","description":"The chat level that looks into it"}}}`),
		Defaults: json.RawMessage(`{"urgent":false,"level":"standard"}`),
		Version:  1,
	})
}
