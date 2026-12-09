package approvalsnodes

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

func TestReviewURL(t *testing.T) {
	for _, c := range []struct {
		base, token, url, problem string
	}{
		{"https://axiom.example.com/", "r1_abc", "https://axiom.example.com/r/r1_abc", ""},
		{"", "r1_abc", "", "this server's public address is not set (Settings › Forms › Public address)"},
		{"https://axiom.example.com", " ", "", "the link has no token"},
	} {
		reg := extensions.NewRegistry()
		reg.Declare(cognition.Nodes)
		b := c.base
		Contribute(reg, func(context.Context, uint64) string { return b })
		var nt cognition.NodeType
		for _, n := range cognition.Nodes.All(reg) {
			if n.ID == ReviewURLID {
				nt = n
			}
		}
		x := &cognition.Exec{Principal: features.LocalPrincipal()}
		out, _, err := nt.Run(x, cognition.Values{"token": c.token})
		if err != nil || out["url"] != c.url || out["problem"] != c.problem {
			t.Errorf("%q %q: %v %v", c.base, c.token, out, err)
		}
	}
}
