package identitynodes_test

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	identitynodes "github.com/SgtFlame/foundation/backend/features/identity/nodes"
	"github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice"
)

// fakeTenants answers AddGuest only.
type fakeTenants struct {
	tenantservice.Service
	got tenantservice.AddGuestArgs
}

func (f *fakeTenants) AddGuest(args tenantservice.AddGuestArgs) tenantservice.AddGuestResponse {
	f.got = args
	if args.Email == "member@example.com" {
		return tenantservice.AddGuestResponse{Common: features.ServiceResponse{Code: 409, Message: "member@example.com is already a member of this tenant"}}
	}
	return tenantservice.AddGuestResponse{Common: features.OK(), UserID: 9007199254740993}
}

// Add guest adds the guest as the run's principal in its tenant and gives
// the user id as text; a refusal leaves by Failed with the service's words.
func TestAddGuest(t *testing.T) {
	fake := &fakeTenants{}
	reg := extensions.NewRegistry()
	identitynodes.Contribute(reg, func() tenantservice.Service { return fake })
	var nt cognition.NodeType
	for _, n := range cognition.Nodes.All(reg) {
		if n.ID == identitynodes.AddGuestID {
			nt = n
		}
	}
	if nt.Run == nil {
		t.Fatal("no Add guest node")
	}
	p := features.Principal{Kind: features.PrincipalUser, UserID: 5, TenantID: 7}
	x := &cognition.Exec{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: p}}
	out, exit, err := nt.Run(x, cognition.Values{"email": "dana@client.example", "name": "Dana"})
	if err != nil || exit != cognition.Then || out["user"] != "9007199254740993" {
		t.Fatalf("added: %v %q %v", out, exit, err)
	}
	if fake.got.TenantID != 7 || fake.got.Principal.UserID != 5 || fake.got.Email != "dana@client.example" || fake.got.Name != "Dana" {
		t.Errorf("args = %+v", fake.got)
	}
	out, exit, _ = nt.Run(x, cognition.Values{"email": "member@example.com"})
	if exit != "failed" || out["error"] != "member@example.com is already a member of this tenant" {
		t.Errorf("member: %v %q", out, exit)
	}
	out, exit, _ = nt.Run(x, cognition.Values{"email": " "})
	if exit != "failed" || out["error"] == "" {
		t.Errorf("no email: %v %q", out, exit)
	}
}
