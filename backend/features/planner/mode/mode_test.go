package plannermode_test

import (
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	cognitionnodes "github.com/SgtFlame/foundation/backend/features/cognition/nodes"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	conversationnodes "github.com/SgtFlame/foundation/backend/features/conversation/nodes"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	plannermode "github.com/SgtFlame/foundation/backend/features/planner/mode"
	"github.com/SgtFlame/foundation/backend/features/tools"
	toolsnodes "github.com/SgtFlame/foundation/backend/features/tools/nodes"
)

// The Planner mode's graph resolves with no problems, and the mode is
// offered everywhere and chosen on the Tasks and Calendar apps' tabs.
func TestMode(t *testing.T) {
	reg := extensions.NewRegistry()
	reg.Declare(tools.Tools, tools.Sources)
	cognitionnodes.Contribute(reg)
	conversationnodes.Contribute(reg)
	toolsnodes.Contribute(reg, func() toolsnodes.Deps { return toolsnodes.Deps{Registry: reg} })
	plannermode.Contribute(reg)
	g := plannermode.Graph()
	if res := cognition.CatalogOf(reg).Resolve(g); len(res.Problems) > 0 {
		t.Fatalf("problems: %+v", res.Problems)
	}
	var found bool
	for _, m := range conversation.Modes.All(reg) {
		if m.ID == plannermode.ID {
			found = m.Purpose != "" && m.Focus != nil && len(m.Focus.OfferIn) == 1
		}
	}
	if !found {
		t.Fatal("the Planner mode is not contributed with a purpose and focus")
	}
	raw := ""
	for _, n := range g.Nodes {
		if n.ID == "instructions" || n.ID == "toolList" {
			raw += string(n.Config)
		}
	}
	for _, want := range []string{"calendar.myPlan", "calendar.moveBlock", "tasks.setPlanning", "Out of office", "Never invent a reason"} {
		if !strings.Contains(raw, want) {
			t.Errorf("the mode's graph does not name %q", want)
		}
	}
}
