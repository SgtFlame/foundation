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
	ContributeRender(reg, nil)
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
	out, _, _ = node.Run(&cognition.Exec{}, cognition.Values{"widget": widget, "groups": "nope"})
	if out["problem"] == "" {
		t.Fatal("no problem for bad groups")
	}
}
