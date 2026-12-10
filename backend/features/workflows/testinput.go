package workflows

// Test step (forge 50b-2) runs one step of a workflow's draft on what the
// step before it last gave (its sample), so a person sees its output
// before publishing. TestInput gathers what Prepare step needs for that
// from the draft's records; the test graph runs the step and keeps its
// output as the step's sample, for the steps after it.

// TestCase is what one step's test runs on.
type TestCase struct {
	Snapshot Snapshot `json:"snapshot"` // the draft, as a snapshot
	Items    []any    `json:"items"`    // the items it runs on
	Steps    []any    `json:"steps"`    // the earlier steps' samples as wfStep-like records, for $node
	Trigger  any      `json:"trigger"`  // the trigger's sample data, for $trigger
	Problem  string   `json:"problem"`  // why it cannot be tested yet
}

// TestInput makes the test case of node from a workflow's wfNode and
// wfConnection records. The trigger runs on its sample data: what it last
// gave, else its sample setting (Run by hand), else an empty item. Any
// other step runs on the items its step before it last gave on the output
// that leads here, and needs that step tested first (but the trigger).
func TestInput(nodes, connections []any, node string) TestCase {
	tc := TestCase{Items: []any{}, Steps: []any{}}
	for _, v := range nodes {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		n := Node{ID: str(m["_id"]), Name: str(m["name"]), Kind: str(m["kind"]), Action: str(m["action"])}
		if n.Kind == "" {
			n.Kind = "step"
		}
		n.Params, _ = m["params"].(map[string]any)
		if f, ok := toFloat(m["retries"]); ok {
			n.Retries = &f
		}
		tc.Snapshot.Nodes = append(tc.Snapshot.Nodes, n)
	}
	for _, v := range connections {
		if m, ok := v.(map[string]any); ok {
			c := Connection{From: str(m["from"]), To: str(m["to"])}
			if f, ok := toFloat(m["output"]); ok {
				c.Output = int(f)
			}
			tc.Snapshot.Connections = append(tc.Snapshot.Connections, c)
		}
	}
	samples := map[string]any{}
	for _, v := range nodes {
		if m, ok := v.(map[string]any); ok {
			samples[str(m["_id"])] = m["sample"]
		}
	}
	trigger, _ := tc.Snapshot.Trigger()
	tc.Trigger = triggerData(trigger, samples[trigger.ID])

	rows := Chain(nodes, connections)
	byID := map[string]ChainRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	row, ok := byID[node]
	if !ok {
		tc.Problem = "there is no step " + node
		return tc
	}
	if row.Kind == "trigger" {
		tc.Items = []any{tc.Trigger}
		return tc
	}
	if row.After == "" {
		tc.Problem = "nothing leads to this step yet, so it has nothing to run on"
		return tc
	}
	prev := byID[row.After]
	if prev.Kind == "trigger" {
		tc.Items = []any{tc.Trigger}
	} else {
		items, tested := outputOf(samples[prev.ID], row.Output)
		if !tested {
			tc.Problem = "test " + nameOr(chainNode{name: prev.Name, kind: prev.Kind, action: prev.Action}) + " first: this step runs on what it gives"
			return tc
		}
		tc.Items = items
	}
	// $node: every step before this one on its path, with what it last gave
	for at := row.After; at != ""; at = byID[at].After {
		r := byID[at]
		if r.Kind == "trigger" || r.Name == "" {
			continue
		}
		out := samples[r.ID]
		if out == nil {
			continue
		}
		tc.Steps = append(tc.Steps, map[string]any{"name": r.Name, "output": out, "finishedAt": "0"})
	}
	return tc
}

// triggerData is the trigger's sample data: its last test's first item,
// else its sample setting, else an empty item.
func triggerData(trigger Node, sample any) any {
	if first := firstItem(sample); first != nil {
		return first
	}
	if s, ok := trigger.Params["sample"].(map[string]any); ok {
		return s
	}
	return map[string]any{}
}

// outputOf gives the items a step's sample holds on one output, and
// whether it was tested at all. A sample is a list per output.
func outputOf(sample any, output int) ([]any, bool) {
	lists, ok := sample.([]any)
	if !ok {
		return nil, false
	}
	if output < len(lists) {
		if items, ok := lists[output].([]any); ok {
			return items, true
		}
	}
	return []any{}, true
}
