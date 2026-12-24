package dnstest_test

import (
	"context"
	"encoding/json"
	"net"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/dns/contracttest"
	"github.com/SgtFlame/foundation/backend/features/dns/dnstest"
)

func open(t *testing.T, s *dnstest.Server) (call, control contracttest.Caller) {
	t.Helper()
	ctx := adapter.Context{Context: context.Background()}
	sess, err := s.Impl().Open(ctx, adapter.Connection{ID: "c", Type: dnstest.TypeID})
	if err != nil {
		t.Fatal(err)
	}
	of := func(contract string) contracttest.Caller {
		return func(op string, args any) (json.RawMessage, error) {
			raw, _ := json.Marshal(args)
			c := ctx
			c.Contract = contract
			return sess.Call(c, op, raw)
		}
	}
	return of(dns.ContractRef), of(dnstest.ControlRef)
}

func TestContractSuite(t *testing.T) {
	call, control := open(t, dnstest.New())
	contracttest.Run(t, call, contracttest.Options{Domain: "example.test", ByHand: func(zone string, r dns.Record) {
		if _, err := control("put", map[string]any{"zone": zone, "name": r.Name, "type": r.Type, "ttl": r.TTL, "values": r.Values}); err != nil {
			t.Fatal(err)
		}
	}})
}

type nobody struct{ asked string }

func (n *nobody) LookupNS(_ context.Context, name string) ([]*net.NS, error) {
	n.asked = name
	return nil, &net.DNSError{IsNotFound: true}
}

func TestControl(t *testing.T) {
	s, real := dnstest.New(), &nobody{}
	call, control := open(t, s)
	r := s.Resolver(real)
	if _, err := r.LookupNS(context.Background(), "example.test"); err == nil || real.asked != "" {
		t.Fatal("a .test domain nobody pointed was found, or asked of real servers")
	}
	_, _ = control("delegate", map[string]any{"zone": "example.test"})
	if ns, err := r.LookupNS(context.Background(), "example.test."); err != nil || len(ns) != 2 || ns[0].Host != "ns1.dns.test." {
		t.Fatal(ns, err)
	}
	if _, _ = r.LookupNS(context.Background(), "example.org"); real.asked != "example.org" {
		t.Fatal("a real domain was not asked of real servers")
	}
	_, _ = control("fail", map[string]any{"operation": "check", "kind": "auth"})
	if _, err := call("check", nil); dns.Code(err) != connectors.CodeAuth {
		t.Fatal(err)
	}
	if _, err := call("check", nil); err != nil {
		t.Fatal(err)
	}
}
