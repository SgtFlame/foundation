package textnodes_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	textnodes "github.com/SgtFlame/foundation/backend/features/text/nodes"
)

func TestRenderPDF(t *testing.T) {
	reg := extensions.NewRegistry()
	reg.Declare(cognition.Nodes)
	textnodes.ContributePDF(reg, nil)
	var node cognition.NodeType
	for _, n := range cognition.Nodes.All(reg) {
		if n.ID == textnodes.PDFRenderID {
			node = n
		}
	}
	layout := map[string]any{"title": "Invoice INV-0001", "accent": "#0b7285", "blocks": []any{
		map[string]any{"type": "heading", "text": "Invoice", "level": 1.0},
		map[string]any{"type": "table", "head": []any{"Item", "Amount"}, "rows": []any{[]any{"Hours", "100.00"}}},
		map[string]any{"type": "totals", "items": []any{map[string]any{"label": "Total", "value": "100.00", "bold": true}}},
	}}
	out, _, err := node.Run(&cognition.Exec{}, cognition.Values{"layout": layout})
	if err != nil || out["problem"] != "" || out["name"] != "invoice-inv-0001.pdf" {
		t.Fatalf("%v %v %v", out["problem"], out["name"], err)
	}
	if b, _ := base64.StdEncoding.DecodeString(out["pdf"].(string)); !strings.HasPrefix(string(b), "%PDF-") {
		t.Fatal("not a PDF")
	}
	out, _, _ = node.Run(&cognition.Exec{}, cognition.Values{"layout": map[string]any{"blocks": []any{map[string]any{"type": "script"}}}, "name": "Q 7.pdf"})
	if out["problem"] == "" || out["pdf"] != "" || out["name"] != "q-7.pdf" {
		t.Fatalf("bad layout drawn: %v", out)
	}
}
