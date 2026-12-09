package uicomponents

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/ui"
)

// A timeline needs to know where its rows start (forge 47a).
func TestTimelineNeedsStart(t *testing.T) {
	reg := extensions.NewRegistry()
	if err := Contribute(reg); err != nil {
		t.Fatal(err)
	}
	catalog := ui.Catalog(reg)
	if p := ui.Validate(catalog, ui.N("mui.timeline", "t").P("endField", "due")); len(p) != 1 {
		t.Errorf("a timeline without startField: %+v", p)
	}
	if p := ui.Validate(catalog, ui.N("mui.timeline", "t").P("startField", "start").P("zoom", "decade")); len(p) != 1 {
		t.Errorf("a timeline with an unknown zoom: %+v", p)
	}
	if p := ui.Validate(catalog, ui.N("mui.timeline", "t").P("startField", "start").P("zoom", "month")); len(p) != 0 {
		t.Errorf("a valid timeline: %+v", p)
	}
}
