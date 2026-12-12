package invites_test

import (
	"context"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/nexus/invites"
)

// Codes are unique, the same for one invite, and found again as typed.
func TestCodes(t *testing.T) {
	srv := natsd.StartTest(t)
	ctx := context.Background()
	a, err := invites.Reserve(ctx, srv.JS(), 1, "inv1")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := invites.Reserve(ctx, srv.JS(), 1, "inv1")
	other, _ := invites.Reserve(ctx, srv.JS(), 2, "inv1")
	if a != again || a == other || len(a) != invites.CodeLength {
		t.Fatalf("codes %q %q %q", a, again, other)
	}
	got, ok, err := invites.Lookup(ctx, srv.JS(), " "+a[:4]+"-"+a[4:]+" ")
	if err != nil || !ok || got.Tenant != 1 || got.Invite != "inv1" {
		t.Fatalf("lookup: %+v %v %v", got, ok, err)
	}
	if _, ok, _ := invites.Lookup(ctx, srv.JS(), "ZZZZZZZZ"); ok {
		t.Fatal("an unknown code was found")
	}
	if invites.JoinURL([]string{"chat.example.com"}, "tok") != "https://chat.example.com/join/tok" || invites.JoinURL(nil, "tok") != "/join/tok" {
		t.Fatal("join links")
	}
}

func nodes(t *testing.T, d invites.Deps) (code, mail cognition.NodeType) {
	reg := extensions.NewRegistry()
	reg.Declare(cognition.Nodes)
	invites.Contribute(reg, func() invites.Deps { return d })
	for _, n := range cognition.Nodes.All(reg) {
		switch n.ID {
		case invites.CodeID:
			code = n
		case invites.MailID:
			mail = n
		}
	}
	return code, mail
}

// Only the Nexus app's graphs make codes and mail invites, through the
// connection they name.
func TestNodes(t *testing.T) {
	srv := natsd.StartTest(t)
	var sent []string
	code, mail := nodes(t, invites.Deps{JetStream: srv.JS(),
		Member: func(_ context.Context, _ uint64, email string) (uint64, bool) { return 7, email == "ana@example.com" },
		Send: func(_ context.Context, tenant uint64, connection string, m invites.Mail) error {
			sent = append(sent, connection+" "+m.To)
			return nil
		}})
	app := features.ServiceArgs{Ctx: context.Background(), Principal: features.AppPrincipal(1, "nexus")}
	x := &cognition.Exec{ServiceArgs: app, Owner: "app:nexus"}
	out, _, err := code.Run(x, cognition.Values{"invite": "i1"})
	if err != nil || len(out["code"].(string)) != invites.CodeLength {
		t.Fatalf("code: %v %v", out, err)
	}
	if _, _, err := code.Run(&cognition.Exec{ServiceArgs: app, Owner: "app:other"}, cognition.Values{"invite": "i1"}); err == nil {
		t.Fatal("another app's graph made a code")
	}

	in := cognition.Values{"email": "guest@outside.org", "token": "i1_tok", "space": "Beta", "by": "7", "connection": "tenant-mail"}
	if out, exit, _ := mail.Run(x, in); exit != cognition.Then || out["sent"] != true {
		t.Fatalf("mail: %v %s", out, exit)
	}
	if out, _, _ := mail.Run(x, cognition.Values{"email": "ana@example.com", "token": "t"}); out["member"] != "7" || out["sent"] != false {
		t.Fatalf("a member: %v", out)
	}
	other := &cognition.Exec{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: features.AppPrincipal(1, "crm")}}
	if _, exit, _ := mail.Run(other, in); exit != "failed" {
		t.Fatal("another app mailed an invite")
	}
	if len(sent) != 1 || sent[0] != "tenant-mail guest@outside.org" {
		t.Fatalf("sent: %v", sent)
	}
}
