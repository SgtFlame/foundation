// Package workflowsnodes is the workflows' Cognition nodes (forge 50a-1):
// Expand parameters fills a step's {{ expressions }} for one item, and
// Step catalog lists what a step may run. The engine is the workflows
// app's graphs; these are the parts a blueprint cannot do.
package workflowsnodes

import (
	"encoding/json"
	"time"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/tools"
	uinodes "github.com/SgtFlame/foundation/backend/features/ui/nodes"
	"github.com/SgtFlame/foundation/backend/features/workflows"
)

// The node types' ids.
const (
	ExpandID = "workflows.expand"
	StepsID  = "workflows.steps"
)

var kinds = []string{livenodes.KindCommand, livenodes.KindAction, livenodes.KindTrigger, livenodes.KindQuery, cognition.KindFunction, cognition.KindAgent, uinodes.KindHandler}

// Contribute registers the nodes; registry is where the tools are, read
// when Step catalog runs.
func Contribute(reg *extensions.Registry) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: ExpandID, Source: "workflows", Order: 980}, Title: "Expand parameters", Category: "Workflows",
		Description: "Fills a workflow step's parameters for one item: every {{ expression }} in its strings is evaluated over $json (the item), $trigger (the run's trigger data), $node[\"Name\"].json (an earlier step's output), $now, $today and $vars, with the expression language's functions and addDays, addHours, formatDate, slug, firstName, pluck and default. A string that is one expression keeps the value's type (a number, a list). An expression that fails keeps its text and is listed in problems, so the step can fail with a reason rather than run with a guess.",
		Example:     "Expand parameters of a Create task step with the form submission as the item, into Call tool's args",
		Tags:        []string{"workflows", "expression", "template", "variables"},
		Kinds:       kinds,
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "params", Name: "Parameters", Type: cognition.Any, Description: "The step's parameters as the workflow holds them"},
				{ID: "item", Name: "Item", Type: cognition.Any, Optional: true, Description: "The item it runs on: $json"},
				{ID: "trigger", Name: "Trigger", Type: cognition.Any, Optional: true, Description: "The run's trigger data: $trigger"},
				{ID: "nodes", Name: "Steps", Type: "json", Optional: true, Description: "Earlier steps' outputs by name, each {json, items}: $node"},
				{ID: "vars", Name: "Variables", Type: "json", Optional: true, Description: "The workflow's variables: $vars"},
				{ID: "now", Name: "Now", Type: "string", Optional: true, Description: "The time it runs at, RFC 3339; the clock when empty"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("value", "Value", cognition.Any, "The parameters with every expression's value in place"),
				cognition.DataPin("problems", "Problems", "json", "The expressions that failed, each {path, message}"),
				cognition.DataPin("ok", "OK", "bool", "Whether every expression was evaluated"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			c := workflows.Context{JSON: in["item"], Trigger: in["trigger"], Nodes: object(in["nodes"]), Vars: object(in["vars"])}
			if s, _ := in["now"].(string); s != "" {
				if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
					c.Now = t
				}
			}
			v, problems := workflows.Expand(plain(in["params"]), c)
			list := make([]any, len(problems))
			for i, p := range problems {
				list[i] = map[string]any{"path": p.Path, "message": p.Message}
			}
			return cognition.Values{"value": v, "problems": list, "ok": len(problems) == 0}, "", nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: StepsID, Source: "workflows", Order: 981}, Title: "Step catalog", Category: "Workflows",
		Description: "What a workflow's steps may run, as the run's principal may: the built-in steps (Set fields, Filter, IF, Delay, Stop and fail, Do nothing), then each installed app's tools and the record writes, by app; and the triggers a workflow may start from. Each has its id, title, description, app, effect, the input schema its parameters fill, its outputs (IF's true and false) and whether it runs per item.",
		Example:     "Step catalog into the step picker's list, grouped by app",
		Tags:        []string{"workflows", "tools", "catalog"},
		Kinds:       kinds,
		Pins: cognition.Pins{
			Out: []cognition.Pin{
				cognition.DataPin("steps", "Steps", "json", "The steps, built-ins first"),
				cognition.DataPin("triggers", "Triggers", "json", "The triggers"),
				cognition.DataPin("functions", "Functions", "json", "The functions expressions may call beyond the language's own, each {name, signature, description, example}"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			return cognition.Values{
				"steps":     plain(workflows.Catalog(tools.Available(reg, x.ServiceArgs))),
				"triggers":  plain(workflows.Triggers),
				"functions": plain(workflows.Functions),
			}, "", nil
		},
	})
}

// plain is a value as JSON reads it back (maps, lists, float64), so the
// expression language and the graph's other nodes see one shape.
func plain(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if json.Unmarshal(raw, &out) != nil {
		return v
	}
	return out
}

func object(v any) map[string]any {
	m, _ := plain(v).(map[string]any)
	return m
}
