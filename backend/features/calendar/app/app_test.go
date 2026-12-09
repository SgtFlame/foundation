package calendarapp_test

import (
	"encoding/json"
	"slices"
	"testing"

	calendarapp "github.com/SgtFlame/foundation/backend/features/calendar/app"
)

// The manifest names only parts the app holds, and every graph is the app's.
func TestDocument(t *testing.T) {
	d, err := calendarapp.Document()
	if err != nil {
		t.Fatal(err)
	}
	var graphs, types []string
	for _, g := range d.Parts.Graphs {
		graphs = append(graphs, g.ID)
		if g.Graph.Owner != "app:"+calendarapp.AppID {
			t.Errorf("graph %s is owned by %q", g.ID, g.Graph.Owner)
		}
	}
	for _, e := range d.Parts.Entities {
		types = append(types, e.ID)
	}
	m := d.Manifest
	for _, e := range m.Entities {
		if e == "taskItem" || e == "tasksProject" { // the Tasks app's, which its planner role reads (forge 46c)
			continue
		}
		if !slices.Contains(types, e) {
			t.Errorf("entity %s has no file", e)
		}
	}
	need := []string{}
	for _, c := range m.Commands {
		need = append(need, c.Graph)
	}
	for _, tr := range m.Triggers {
		need = append(need, tr.Graph)
	}
	for _, tl := range m.Tools {
		need = append(need, tl.Graph)
	}
	for _, g := range need {
		if !slices.Contains(graphs, g) {
			t.Errorf("graph %s has no file", g)
		}
	}
	// and the jobs its graphs enqueue and the graphs they call
	for _, g := range d.Parts.Graphs {
		for _, n := range g.Graph.Nodes {
			var c struct{ Graph string }
			if (n.Type == "jobs.enqueue" || n.Type == "flow.callGraph") && json.Unmarshal(n.Config, &c) == nil {
				need = append(need, c.Graph)
			}
		}
	}
	// and the agent graphs an agent record names (calendar-scheduler,
	// a Nexus agent's graph, forge 28m-2)
	for _, g := range d.Parts.Graphs {
		if g.Graph.Kind == "agent" {
			need = append(need, g.Graph.ID)
		}
	}
	for _, g := range graphs {
		if !slices.Contains(need, g) {
			t.Errorf("graph %s is not used", g)
		}
	}
}
