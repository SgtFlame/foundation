package authz

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
)

// Forge 68s-2: a voucher allows its own action where the grants deny, and
// never once a context asks for grants alone.
func TestVouch(t *testing.T) {
	ctx := context.Background()
	pol := testPolicy(t)
	Install(pol)
	t.Cleanup(func() { Install(nil) })
	user := features.Principal{Kind: features.PrincipalUser, UserID: 3, TenantID: 1}
	if Check(ctx, user, "volume.read", "tenant:1/volume:7").Allowed {
		t.Fatal("allowed with no grant")
	}
	Vouch("volume.read", "test", func(_ context.Context, p features.Principal, resource string) (string, bool) {
		return "the test", p.UserID == 3 && resource == "tenant:1/volume:7"
	})
	t.Cleanup(func() { Vouch("volume.read", "test", nil) })
	if d := Check(ctx, user, "volume.read", "tenant:1/volume:7"); !d.Allowed || d.Reason != "the test" {
		t.Fatalf("not vouched: %+v", d)
	}
	if Check(ctx, user, "volume.write", "tenant:1/volume:7").Allowed || Check(ctx, user, "volume.read", "tenant:1/volume:8").Allowed {
		t.Fatal("vouched beyond its action or resource")
	}
	if Check(WithoutVouchers(ctx), user, "volume.read", "tenant:1/volume:7").Allowed {
		t.Fatal("vouched on a context deciding by grants alone")
	}
}
