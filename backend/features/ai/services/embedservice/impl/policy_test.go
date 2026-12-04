package impl

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/embedservice"
	"github.com/SgtFlame/foundation/backend/features/ai/settings"
	"github.com/SgtFlame/foundation/backend/features/dataclass"
)

type sections map[string]string

func (s sections) Resolved(_ features.ServiceArgs, section string) (json.RawMessage, error) {
	return json.RawMessage(s[section]), nil
}

// An embedding call is checked against the classes its texts hold (forge
// 64f-2), from its Meta or its run, and refused with no fallback.
func TestEmbedPolicy(t *testing.T) {
	p := &fakeProvider{}
	s := newService(WithProvider(p), WithConfig(sections{
		aisettings.ModelsID: `{"models": [{"id": "fake", "provider": "gemini", "model": "fake", "kind": "embed", "terms": {"runsIn": "vendorCloud"}}]}`,
		aisettings.PolicyID: `{"rules": [{"class": "mnpi", "runsIn": "firmNetwork", "fallback": "fake"}]}`,
	}, ""))
	if resp := s.Embed(embedservice.EmbedArgs{Texts: []string{"a"}}); resp.Common.Code != http.StatusOK {
		t.Fatalf("no class: %+v", resp.Common)
	}
	meta := embedservice.EmbedArgs{ServiceArgs: features.ServiceArgs{Meta: features.Meta{Classes: dataclass.Of(dataclass.MNPI)}}, Texts: []string{"a"}}
	ctx := dataclass.Ensure(context.Background())
	dataclass.Note(ctx, dataclass.MNPI)
	run := embedservice.EmbedArgs{ServiceArgs: features.ServiceArgs{Ctx: ctx}, Texts: []string{"a"}}
	for name, args := range map[string]embedservice.EmbedArgs{"meta": meta, "run": run} {
		calls := len(p.calls)
		resp := s.Embed(args)
		if resp.Common.Code != http.StatusForbidden || resp.Common.ErrorCode != "model_not_allowed" || len(p.calls) != calls {
			t.Fatalf("%s: %+v", name, resp.Common)
		}
	}
}
