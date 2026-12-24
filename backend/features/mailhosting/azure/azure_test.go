package azure_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/azure/arm"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/mailhosting"
	"github.com/SgtFlame/foundation/backend/features/mailhosting/azure"
	"github.com/SgtFlame/foundation/backend/features/mailhosting/azure/hostingsim"
	"github.com/SgtFlame/foundation/backend/features/mailhosting/contracttest"
)

func open(t *testing.T, s *hostingsim.Server, secret string) contracttest.Caller {
	t.Helper()
	settings, _ := json.Marshal(map[string]string{"tenantId": hostingsim.Tenant, "clientId": hostingsim.Client, "clientSecret": secret, "subscriptionId": hostingsim.Subscription, "resourceGroup": hostingsim.Group, "service": hostingsim.Service})
	ctx := adapter.Context{Context: context.Background()}
	sess, err := azure.Impl(arm.Options{Login: s.URL, Management: s.URL}).Open(ctx, adapter.Connection{ID: "c", Type: azure.TypeID, Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		return sess.Call(ctx, op, raw)
	}
}

func TestContractSuite(t *testing.T) {
	s := hostingsim.Start(t)
	contracttest.Run(t, open(t, s, hostingsim.Secret), contracttest.Options{Domain: "example.com", Senders: func() []string { return s.Senders("example.com") }})
	if l := s.Linked(); len(l) != 2 || !slices.Contains(l, hostingsim.Email+"/domains/Elsewhere.example") {
		t.Fatalf("the other domain it sends for was not kept: %v", l)
	}
}

// A failed check says so and is asked for again; Azure's refusal to
// register an address and a wrong secret are told as they are.
func TestRefusals(t *testing.T) {
	s := hostingsim.Start(t)
	call := open(t, s, hostingsim.Secret)
	s.Refuse["SPF"], s.NoSenders = true, true
	var r struct{ Domain mailhosting.Domain }
	for range 6 {
		for _, op := range []string{"domain.ensure", "domain.verify", "domain.get"} {
			raw, err := call(op, map[string]string{"domain": "example.com"})
			if err != nil {
				t.Fatal(op, err)
			}
			r.Domain = mailhosting.Domain{}
			_ = json.Unmarshal(raw, &r)
		}
	}
	if r.Domain.Proven() || r.Domain.Checks[0].State != mailhosting.Verified {
		t.Fatalf("%+v", r.Domain)
	}
	s.Refuse["SPF"] = false
	for range 3 {
		if _, err := call("domain.verify", map[string]string{"domain": "example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := call("domain.get", map[string]string{"domain": "example.com"})
	if _ = json.Unmarshal(raw, &r); !r.Domain.Proven() {
		t.Fatalf("%+v", r.Domain)
	}
	if _, err := call("sender.ensure", map[string]string{"domain": "example.com", "name": "maya"}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatal(err)
	}
	if _, err := open(t, s, "wrong")("check", nil); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatal(err)
	}
}
