package conversationsettings_test

import (
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/config"
	conversationsettings "github.com/SgtFlame/foundation/backend/features/conversation/settings"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// Modes stored while the default mode was called Personal are read with its
// new name, and a name somebody chose is kept.
func TestStoredModesTakeTheDefaultModesName(t *testing.T) {
	reg := extensions.NewRegistry()
	conversationsettings.Contribute(reg)
	var section config.Section
	for _, s := range config.Sections.All(reg) {
		if s.ID == conversationsettings.ModesID {
			section = s
		}
	}
	if section.Migrate == nil {
		t.Fatal("chat.modes has no migration")
	}
	for _, c := range []struct {
		id, label string
		from      int
		want      string
	}{
		{"personal", "Personal", 1, "Default"},
		{"personal", "My chat", 1, "My chat"},
		{"mine", "Personal", 1, "Personal"},
		{"personal", "Personal", 2, "Personal"}, // renamed back since
	} {
		old := map[string]any{"modes": []any{map[string]any{"id": c.id, "label": c.label}}}
		got, err := section.Migrate(old, c.from)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(got)
		var modes conversationsettings.Modes
		if err := json.Unmarshal(b, &modes); err != nil {
			t.Fatal(err)
		}
		if modes.Modes[0].Label != c.want {
			t.Errorf("%s %q from version %d reads %q, want %q", c.id, c.label, c.from, modes.Modes[0].Label, c.want)
		}
	}
	if got, err := section.Migrate(map[string]any{}, 1); err != nil || len(got) != 0 {
		t.Errorf("nothing stored: %v, %v", got, err)
	}
}
