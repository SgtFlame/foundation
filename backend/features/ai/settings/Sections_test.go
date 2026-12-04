package aisettings

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// Every section's schema parses and its defaults pass it (forge 64f-1
// added providers and Claude models to them).
func TestSectionsValidate(t *testing.T) {
	reg := extensions.NewRegistry()
	reg.Declare(config.Sections)
	Contribute(reg)
	for _, s := range config.Sections.All(reg) {
		schema, err := config.ParseSchema(s.Schema)
		if err != nil {
			t.Fatalf("%s: %v", s.ID, err)
		}
		value, err := config.Decode(s.Defaults)
		if err != nil {
			t.Fatalf("%s defaults: %v", s.ID, err)
		}
		if errs := schema.Validate(value); len(errs) > 0 {
			t.Errorf("%s defaults: %v", s.ID, errs)
		}
	}
	var p Providers
	p.Azure.BaseURL = "https://x"
	if p.Endpoint(ProviderAzure).BaseURL != "https://x" || p.Endpoint("nowhere") != (Endpoint{}) {
		t.Error("Endpoint")
	}
}
