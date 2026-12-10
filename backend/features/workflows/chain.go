package workflows

import (
	"fmt"
	"sort"
)

// The simple view (forge 50b-1) draws a workflow as a chain: the trigger,
// then each step in the order its runs reach it, a branch's steps indented
// under the output they hang from. Chain works that order out of the
// workflow's wfNode and wfConnection records, and gives each row the
// variables a step there may insert ({{ $json.x }}, {{ $node["Find"].json.id }}),
// with sample values from the samples earlier steps keep.

// ChainRow is one row of the chain.
type ChainRow struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Kind      string         `json:"kind"`
	Action    string         `json:"action"`
	Params    map[string]any `json:"params"`
	Depth     int            `json:"depth"`
	After     string         `json:"after"`  // the step it follows, "" for the trigger and unreached steps
	Output    int            `json:"output"` // which output of After leads here
	Branch    string         `json:"branch"` // that output's name when After has several ("true", "false")
	Outputs   []string       `json:"outputs"`
	Unreached bool           `json:"unreached"`
	Number    int            `json:"number"` // 1 for the first step after the trigger
	Variables []Variable     `json:"variables"`
	Sample    any            `json:"sample"`
}

// Variable is a value a step's field may insert.
type Variable struct {
	Path   string `json:"path"`
	Label  string `json:"label"`
	Group  string `json:"group"`
	Sample any    `json:"sample,omitempty"`
}

type chainNode struct {
	id, name, kind, action string
	params                 map[string]any
	sample                 any
}

type chainEdge struct {
	from, to string
	output   int
}

// OutputsOf gives a step's outputs by name: a built-in's or a trigger's
// from the catalog, a tool's one main output.
func OutputsOf(action, kind string) []string {
	if kind == "trigger" {
		return []string{"main"}
	}
	if s, ok := Builtin(action); ok {
		return s.Outputs
	}
	return []string{"main"}
}

// Chain orders a workflow's steps for the simple view. nodes are wfNode
// records ({_id, name, kind, action, params, sample}), connections
// wfConnection records ({from, output, to}).
func Chain(nodes, connections []any) []ChainRow {
	var ns []chainNode
	byID := map[string]chainNode{}
	for _, v := range nodes {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		n := chainNode{id: str(m["_id"]), name: str(m["name"]), kind: str(m["kind"]), action: str(m["action"]), sample: m["sample"]}
		if n.id == "" {
			continue
		}
		if n.kind == "" {
			n.kind = "step"
		}
		n.params, _ = m["params"].(map[string]any)
		if n.params == nil {
			n.params = map[string]any{}
		}
		ns = append(ns, n)
		byID[n.id] = n
	}
	sort.SliceStable(ns, func(i, j int) bool { return ns[i].id < ns[j].id })
	var es []chainEdge
	for _, v := range connections {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		e := chainEdge{from: str(m["from"]), to: str(m["to"])}
		if f, ok := toFloat(m["output"]); ok {
			e.output = int(f)
		}
		if _, ok := byID[e.from]; !ok {
			continue
		}
		if _, ok := byID[e.to]; !ok {
			continue
		}
		es = append(es, e)
	}
	// outputs first, then the order the connections were made in (ids)
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].from != es[j].from {
			return es[i].from < es[j].from
		}
		return es[i].output < es[j].output
	})

	rows := []ChainRow{}
	seen := map[string]bool{}
	var walk func(id, after string, output, depth int, path []chainNode)
	walk = func(id, after string, output, depth int, path []chainNode) {
		if seen[id] {
			return
		}
		seen[id] = true
		n := byID[id]
		row := ChainRow{ID: id, Name: n.name, Kind: n.kind, Action: n.action, Params: n.params, Depth: depth, After: after, Output: output,
			Outputs: OutputsOf(n.action, n.kind), Sample: n.sample}
		if after != "" {
			if outs := OutputsOf(byID[after].action, byID[after].kind); len(outs) > 1 && output < len(outs) {
				row.Branch = outs[output]
			}
		}
		row.Variables = variablesFor(path, byID)
		rows = append(rows, row)
		for _, e := range es {
			if e.from != id {
				continue
			}
			d := depth
			if len(row.Outputs) > 1 {
				d = depth + 1
			}
			walk(e.to, id, e.output, d, appendPath(path, n))
		}
	}
	for _, n := range ns {
		if n.kind == "trigger" {
			walk(n.id, "", 0, 0, nil)
		}
	}
	for _, n := range ns {
		if !seen[n.id] {
			seen[n.id] = true
			rows = append(rows, ChainRow{ID: n.id, Name: n.name, Kind: n.kind, Action: n.action, Params: n.params, Outputs: OutputsOf(n.action, n.kind),
				Unreached: true, Sample: n.sample, Variables: variablesFor(nil, byID)})
		}
	}
	num := 0
	for i := range rows {
		if rows[i].Kind != "trigger" {
			num++
			rows[i].Number = num
		}
	}
	return rows
}

// appendPath adds a step to the steps before the next one, as a copy.
func appendPath(path []chainNode, n chainNode) []chainNode {
	return append(append([]chainNode{}, path...), n)
}

// variablesFor lists what a step after path (the trigger first) may
// insert: the previous step's item fields as $json, each earlier step's as
// $node["Name"].json, the trigger's data as $trigger, then the clock.
func variablesFor(path []chainNode, _ map[string]chainNode) []Variable {
	vars := []Variable{}
	if len(path) > 0 {
		prev := path[len(path)-1]
		group := "Previous step: " + nameOr(prev)
		vars = append(vars, Variable{Path: "$json", Label: "The whole item", Group: group, Sample: firstItem(prev.sample)})
		vars = append(vars, fieldsOf("$json", firstItem(prev.sample), group)...)
		for i := len(path) - 1; i >= 0; i-- {
			n := path[i]
			if n.kind == "trigger" {
				group := "Trigger"
				vars = append(vars, Variable{Path: "$trigger", Label: "The trigger's data", Group: group, Sample: firstItem(n.sample)})
				vars = append(vars, fieldsOf("$trigger", firstItem(n.sample), group)...)
				continue
			}
			if n.name == "" {
				continue
			}
			base := fmt.Sprintf("$node[%q].json", n.name)
			group := "Step: " + n.name
			vars = append(vars, Variable{Path: base, Label: "Its first item", Group: group, Sample: firstItem(n.sample)})
			vars = append(vars, fieldsOf(base, firstItem(n.sample), group)...)
		}
	}
	vars = append(vars,
		Variable{Path: "$now", Label: "Now (date and time, UTC)", Group: "Time"},
		Variable{Path: "$today", Label: "Today (date, UTC)", Group: "Time"})
	return vars
}

func nameOr(n chainNode) string {
	if n.name != "" {
		return n.name
	}
	if n.kind == "trigger" {
		return "Trigger"
	}
	return n.action
}

// firstItem is a sample's first item: samples are a step's last output,
// a list of items (or, for the trigger, its data).
func firstItem(sample any) any {
	switch s := sample.(type) {
	case []any:
		if len(s) == 0 {
			return nil
		}
		if inner, ok := s[0].([]any); ok { // items per output
			if len(inner) == 0 {
				return nil
			}
			return inner[0]
		}
		return s[0]
	default:
		return s
	}
}

// fieldsOf lists an object's fields as paths under base, two levels deep,
// in name order.
func fieldsOf(base string, v any, group string) []Variable {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Variable
	for _, k := range keys {
		p := base + accessor(k)
		out = append(out, Variable{Path: p, Label: k, Group: group, Sample: m[k]})
		if inner, ok := m[k].(map[string]any); ok {
			ikeys := make([]string, 0, len(inner))
			for ik := range inner {
				ikeys = append(ikeys, ik)
			}
			sort.Strings(ikeys)
			for _, ik := range ikeys {
				out = append(out, Variable{Path: p + accessor(ik), Label: k + " › " + ik, Group: group, Sample: inner[ik]})
			}
		}
	}
	return out
}

// accessor is how a field is reached in an expression: .name for a plain
// name, ["the name"] for any other.
func accessor(k string) string {
	ok := k != ""
	for i, r := range k {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			ok = false
			break
		}
	}
	if ok {
		return "." + k
	}
	return fmt.Sprintf("[%q]", k)
}

func str(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case nil:
		return ""
	default:
		return fmt.Sprint(s)
	}
}
