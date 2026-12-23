package conversationsettings_test

import (
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	conversationsettings "github.com/SgtFlame/foundation/backend/features/conversation/settings"
)

type stored string

func (s stored) Resolved(features.ServiceArgs, string) (json.RawMessage, error) {
	return json.RawMessage(s), nil
}

// A mode that needs a permission is there only for those who hold it (forge
// 72f-1). Before a policy is installed a user holds every one, and nobody
// signed in none.
func TestAModeMayNeedAPermission(t *testing.T) {
	modes := stored(`{"modes":[{"id":"personal","label":"Personal","default":true},{"id":"operator","label":"Operator","needs":"infra.read"}]}`)
	for _, c := range []struct {
		who  features.Principal
		want bool
	}{{features.LocalPrincipal(), true}, {features.AnonymousPrincipal(), false}} {
		got, err := conversationsettings.ReadModes(modes, features.ServiceArgs{Ctx: t.Context(), Principal: c.who})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := got.Find("operator"); ok != c.want {
			t.Errorf("%s sees the mode: %v", c.who.Kind, ok)
		}
		if _, ok := got.Find("personal"); !ok {
			t.Errorf("%s does not see the other mode", c.who.Kind)
		}
	}
}
