package aisettings

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/dataclass"
)

func TestPolicyDecides(t *testing.T) {
	catalog := Models{Models: []Model{
		{ID: "vendor", Kind: "chat", Terms: Terms{RunsIn: RunsInVendorCloud, Retains: true}},
		{ID: "azure", Kind: "chat", Terms: Terms{RunsIn: RunsInFirmCloud}},
		{ID: "local", Kind: "chat", Terms: Terms{RunsIn: RunsInFirmNetwork}},
		{ID: "embed", Kind: "embed", Terms: Terms{RunsIn: RunsInFirmNetwork}},
	}}
	model := func(id string) Model { m, _ := catalog.ByID(id); return m }
	p := Policy{Rules: []Rule{
		{Class: dataclass.MNPI, RunsIn: RunsInFirmNetwork},
		{Class: dataclass.Confidential, RunsIn: RunsInFirmCloud, Fallback: "azure"},
		{Class: dataclass.Internal, NoTraining: true},
	}}
	for _, c := range []struct {
		model   string
		held    dataclass.Set
		to      string
		fell    bool
		refused dataclass.Class
	}{
		{"vendor", 0, "vendor", false, ""},
		{"vendor", dataclass.Of(dataclass.Internal), "vendor", false, ""},
		{"vendor", dataclass.Of(dataclass.Confidential), "azure", true, ""},
		{"azure", dataclass.Of(dataclass.Confidential), "azure", false, ""},
		{"vendor", dataclass.Of(dataclass.Internal, dataclass.MNPI), "", false, dataclass.MNPI},
		{"azure", dataclass.Of(dataclass.MNPI, dataclass.Confidential), "", false, dataclass.MNPI},
		{"local", dataclass.Of(dataclass.MNPI), "local", false, ""},
	} {
		to, fell, refused := p.Decide(catalog, model(c.model), c.held)
		switch {
		case c.refused != "" && (refused == nil || refused.Class != c.refused):
			t.Errorf("%s holding %v: want refused for %s, got %v", c.model, c.held, c.refused, refused)
		case c.refused == "" && (refused != nil || to.ID != c.to || fell != c.fell):
			t.Errorf("%s holding %v: got %s %v %v", c.model, c.held, to.ID, fell, refused)
		}
	}
	// A model outside the catalog keeps and trains: refused by a training rule
	if _, _, refused := p.Decide(catalog, Model{Model: "gpt-x"}, dataclass.Of(dataclass.Internal)); refused == nil {
		t.Error("an unknown model passed a no-training rule")
	}
	// Allowed models bound every call; a fallback of another kind is no fallback
	q := Policy{AllowedModels: []string{"local"}, Rules: []Rule{{Class: dataclass.Public, Models: []string{"x"}, Fallback: "embed"}}}
	if _, _, refused := q.Decide(catalog, model("vendor"), 0); refused == nil || refused.Class != "" {
		t.Errorf("allowed models: %v", refused)
	}
	if _, _, refused := q.Decide(catalog, model("local"), dataclass.Of(dataclass.Public)); refused == nil {
		t.Error("an embedding model was a chat call's fallback")
	}
	if !p.Restricts() || (Policy{}).Restricts() {
		t.Error("Restricts")
	}
	if p.Check(model("vendor"), dataclass.Of(dataclass.Confidential)) == nil {
		t.Error("Check followed a fallback")
	}
}
