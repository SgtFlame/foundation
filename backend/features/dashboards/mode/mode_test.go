package dashboardsmode_test

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	cognitionnodes "github.com/SgtFlame/foundation/backend/features/cognition/nodes"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	conversationnodes "github.com/SgtFlame/foundation/backend/features/conversation/nodes"
	dashboardsmode "github.com/SgtFlame/foundation/backend/features/dashboards/mode"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	toolsnodes "github.com/SgtFlame/foundation/backend/features/tools/nodes"
)

// The Report Builder's graph resolves without problems and its mode is
// registered with a purpose, focused on the Dashboards app.
func TestMode(t *testing.T) {
	reg := extensions.NewRegistry()
	cognitionnodes.Contribute(reg)
	conversationnodes.Contribute(reg)
	toolsnodes.Contribute(reg, func() toolsnodes.Deps { return toolsnodes.Deps{Registry: reg} })
	dashboardsmode.Contribute(reg)
	for id, g := range map[string]cognition.Graph{dashboardsmode.ModeID: dashboardsmode.Graph()} {
		if g.ID != id || g.Kind != "mode" {
			t.Fatalf("graph %s of kind %s", g.ID, g.Kind)
		}
		r := cognition.CatalogOf(reg).Resolve(g)
		for _, p := range r.Problems {
			t.Errorf("%s problem: %+v", id, p)
		}
	}
	var found bool
	for _, m := range conversation.Modes.All(reg) {
		if m.ID == dashboardsmode.ModeID {
			found = m.Purpose != "" && m.Focus != nil && len(m.Focus.Kinds) > 0
		}
	}
	if !found {
		t.Fatal("the Report Builder mode is not registered with a purpose and focus")
	}
}
