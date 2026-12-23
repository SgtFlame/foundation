package dashboardsnodes

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

func TestRenderChart(t *testing.T) {
	reg := extensions.NewRegistry()
	reg.Declare(cognition.Nodes)
	contributeRender(reg, nil)
	var node cognition.NodeType
	for _, n := range cognition.Nodes.All(reg) {
		if n.ID == RenderID {
			node = n
		}
	}
	widget := map[string]any{"title": "Deals by stage!", "kind": "bar", "spec": `{"entity":"deal","groupBy":"stage","measures":[{"op":"sum","field":"amount"}],"format":"money"}`}
	groups := []any{map[string]any{"key": "won", "label": "Won", "values": map[string]any{"sum_amount": "1200.50"}}}
	out, _, err := node.Run(&cognition.Exec{}, cognition.Values{"widget": widget, "groups": groups, "width": 400.0})
	if err != nil || out["problem"] != "" || out["name"] != "deals-by-stage.png" {
		t.Fatalf("%v %v", out["problem"], err)
	}
	if b, _ := base64.StdEncoding.DecodeString(out["png"].(string)); len(b) < 100 || string(b[1:4]) != "PNG" {
		t.Fatalf("png %d", len(b))
	}
	if svg := out["svg"].(string); !strings.Contains(svg, `width="400"`) || !strings.Contains(svg, ">Won<") {
		t.Fatalf("svg %s", svg)
	}
	// A metric widget's lines, as Read widget names them (forge 72c-2)
	metric := map[string]any{"title": "Memory", "kind": "metric", "spec": map[string]any{"figures": map[string]any{"expr": "x", "unit": "bytes"}}}
	groups = []any{
		map[string]any{"key": "a", "label": "Dec 1", "values": map[string]any{"line1": 3e6}},
		map[string]any{"key": "b", "label": "Dec 2", "values": map[string]any{"line0": 2e6, "line1": 3e6}},
	}
	out, _, err = node.Run(&cognition.Exec{}, cognition.Values{"widget": metric, "groups": groups, "measures": []any{map[string]any{"as": "line0", "label": "nginx"}, map[string]any{"as": "line1", "label": "postgres"}}})
	if svg := out["svg"].(string); err != nil || !strings.Contains(svg, ">postgres<") || !strings.Contains(svg, " MB<") || !strings.Contains(svg, "polyline") {
		t.Fatalf("%v %v %s", err, out["problem"], svg)
	}
	out, _, _ = node.Run(&cognition.Exec{}, cognition.Values{"widget": widget, "groups": "nope"})
	if out["problem"] == "" {
		t.Fatal("no problem for bad groups")
	}
}
