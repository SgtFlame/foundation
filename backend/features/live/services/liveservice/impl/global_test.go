package impl

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/live/services/liveservice"
)

type reach map[uint64][2]bool

func (r reach) Reach(_ context.Context, user uint64) (bool, bool) { return r[user][0], r[user][1] }

// Forge 68e-1: a member's frame naming the global tenant runs there as
// their guest, or as a Global spaces administrator; other members are
// refused, and frames naming other tenants still run as the member.
func TestMemberFramesInTheGlobalTenant(t *testing.T) {
	liveservice.SetGlobal(reach{7: {false, true}, 8: {true, false}})
	t.Cleanup(func() { liveservice.SetGlobal(nil) })
	member := func(u uint64) *conn {
		return &conn{args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: u, TenantID: 1}}}
	}
	if a, f := member(7).ArgsFor("2"); f != nil || a.Principal.TenantID != 2 || a.Principal.Guest {
		t.Fatalf("the administrator runs as %+v (%v)", a.Principal, f)
	}
	if a, f := member(8).ArgsFor("2"); f != nil || a.Principal.TenantID != 2 || !a.Principal.Guest {
		t.Fatalf("a member who joined runs as %+v (%v)", a.Principal, f)
	}
	if _, f := member(9).ArgsFor("2"); f == nil || f.ErrorCode != "not_a_guest" {
		t.Fatalf("a stranger to the global tenant got %+v", f)
	}
	if a, f := member(9).ArgsFor("5"); f != nil || a.Principal.TenantID != 1 {
		t.Fatalf("a frame naming another tenant runs as %+v (%v)", a.Principal, f)
	}
}
