package workflows

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/tools"
)

// Step is one kind of step a workflow's node may run: a built-in (wf.*),
// a trigger (trigger.*) or a server tool by name, with the input schema
// its parameters fill and the outputs its items leave by.
type Step struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// App is who offers it: "built-in", "trigger", or an installed app's id
	App     string          `json:"app"`
	Effect  string          `json:"effect"`
	Input   json.RawMessage `json:"input"`
	Outputs []string        `json:"outputs"`
	// PerItem is whether it runs once per input item (tools, set, IF), else
	// once for all of them (filter keeps or drops each, delay waits once)
	PerItem bool `json:"perItem"`
}

const (
	TriggerManual = "trigger.manual"
	StepFilter    = "wf.filter"
	StepSet       = "wf.set"
	StepIf        = "wf.if"
	StepDelay     = "wf.delay"
	StepStop      = "wf.stop"
	StepNoop      = "wf.noop"
)

// Builtins are the built-in steps (forge 50a-1). The engine's runStep
// graph runs them; every other step id is a tool.
var Builtins = []Step{
	{ID: StepSet, Title: "Set fields", App: "built-in", Effect: "none", PerItem: true, Outputs: []string{"main"},
		Description: "Adds or replaces fields on each item: each field's value may use {{ }} over the item ($json) and earlier steps",
		Input:       json.RawMessage(`{"type":"object","properties":{"fields":{"type":"object","title":"Fields","description":"The fields to set, by name; values may hold {{ expressions }}"},"keepOnly":{"type":"boolean","title":"Keep only these","description":"Drop the item's other fields"}},"required":["fields"]}`)},
	{ID: StepFilter, Title: "Filter", App: "built-in", Effect: "none", PerItem: true, Outputs: []string{"kept"},
		Description: "Keeps only the items whose condition is true, such as {{ $json.amount > 100 }}; the run stops here when none is left",
		Input:       json.RawMessage(`{"type":"object","properties":{"keep":{"type":"boolean","title":"Keep when","description":"A condition per item, such as {{ $json.country == \"FR\" }}"}},"required":["keep"]}`)},
	{ID: StepIf, Title: "IF", App: "built-in", Effect: "none", PerItem: true, Outputs: []string{"true", "false"},
		Description: "Sends each item along true or false by its condition",
		Input:       json.RawMessage(`{"type":"object","properties":{"condition":{"type":"boolean","title":"Condition","description":"A condition per item, such as {{ $json.kind == \"quote\" }}"}},"required":["condition"]}`)},
	{ID: StepDelay, Title: "Delay", App: "built-in", Effect: "none", Outputs: []string{"main"},
		Description: "Waits before the next step, from a minute to 30 days; the run survives a restart while it waits",
		Input:       json.RawMessage(`{"type":"object","properties":{"minutes":{"type":"number","title":"Minutes","description":"How long to wait, 1 to 43200"}},"required":["minutes"]}`)},
	{ID: StepStop, Title: "Stop and fail", App: "built-in", Effect: "none", Outputs: []string{},
		Description: "Ends the run as failed with a message",
		Input:       json.RawMessage(`{"type":"object","properties":{"message":{"type":"string","title":"Message","description":"Why the run failed"}}}`)},
	{ID: StepNoop, Title: "Do nothing", App: "built-in", Effect: "none", Outputs: []string{"main"},
		Description: "Passes its items on unchanged, as a placeholder",
		Input:       json.RawMessage(`{"type":"object","properties":{}}`)},
}

// Triggers are the triggers a workflow may start from. 50a-1 has only the
// manual one; 50a-3 adds the rest.
var Triggers = []Step{
	{ID: TriggerManual, Title: "Run by hand", App: "trigger", Effect: "none", Outputs: []string{"main"},
		Description: "Runs when someone presses Run, or a tool or agent runs it, with the data it is given (the sample when none)",
		Input:       json.RawMessage(`{"type":"object","properties":{"sample":{"type":"object","title":"Sample data","description":"The data a test run starts with"}}}`)},
}

// skipped are tool families a workflow step never runs: building apps,
// definitions, access and the developer's own tools.
var skipped = []string{"forge.", "bp.", "prefab.", "entity.", "app.", "ops.", "sandbox.", "workspace.", "connection.", "job.", "chat.", "infra.", "workflows."}

// Catalog is the built-ins followed by the server tools the caller may run
// from a workflow: installed apps' tools and record writes, by app then
// title.
func Catalog(available []tools.Tool) []Step {
	out := append([]Step{}, Builtins...)
	var ts []Step
	for _, t := range available {
		if t.Client() || t.Effect == tools.EffectUI || skip(t.ID) {
			continue
		}
		app := ""
		if a, ok := strings.CutPrefix(t.Source, "app:"); ok {
			app = a
		} else if strings.HasPrefix(t.ID, "record.") {
			app = "records"
		} else {
			continue
		}
		input := t.Input
		if len(input) == 0 {
			input = json.RawMessage(`{"type":"object"}`)
		}
		title := t.Title
		if title == "" {
			title = t.ID
		}
		ts = append(ts, Step{ID: t.ID, Title: title, Description: t.Description, App: app, Effect: string(t.Effect), Input: input, Outputs: []string{"main"}, PerItem: true})
	}
	sort.Slice(ts, func(i, j int) bool {
		if ts[i].App != ts[j].App {
			return ts[i].App < ts[j].App
		}
		return ts[i].Title < ts[j].Title
	})
	return append(out, ts...)
}

func skip(id string) bool {
	for _, p := range skipped {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

// Builtin finds a built-in step or a trigger by id.
func Builtin(id string) (Step, bool) {
	for _, s := range append(append([]Step{}, Builtins...), Triggers...) {
		if s.ID == id {
			return s, true
		}
	}
	return Step{}, false
}
