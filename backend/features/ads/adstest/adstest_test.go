package adstest_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/ads/adstest"
	"github.com/SgtFlame/foundation/backend/features/ads/contracttest"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
)

func ctxFor(contract string) adapter.Context {
	return adapter.Context{Context: context.Background(), Contract: contract, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
}

func open(t *testing.T, s *adstest.Server, conn, settings string) adapter.Session {
	t.Helper()
	sess, err := s.Impl().Open(ctxFor(ads.ContractRef), adapter.Connection{ID: conn, Type: adstest.TypeID, Tenant: 1, Settings: json.RawMessage(settings)})
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func caller(sess adapter.Session, contract string) contracttest.Caller {
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		c := ctxFor(contract)
		c.Operation = op
		return sess.Call(c, op, raw)
	}
}

func TestContractSuite(t *testing.T) {
	sess := open(t, adstest.New(), "c1", `{}`)
	control := caller(sess, adstest.ControlRef)
	contracttest.Run(t, caller(sess, ads.ContractRef), contracttest.Options{Seed: func() (string, string, string, string, error) {
		for _, step := range []struct {
			op   string
			args map[string]any
		}{
			{"account", map[string]any{"id": "acc-1", "name": "Axiom", "currency": "usd", "zone": "America/Chicago"}},
			{"campaign", map[string]any{"id": "c-1", "name": "launch-week", "account": "acc-1"}},
			{"spend", map[string]any{"campaign": "c-1", "day": "2026-12-01", "amount": "42.50", "clicks": 87}},
			{"spend", map[string]any{"campaign": "c-1", "day": "2026-12-02", "amount": "10"}},
		} {
			if _, err := control(step.op, step.args); err != nil {
				return "", "", "", "", err
			}
		}
		return "acc-1", "c-1", "2026-12-01", "42.50", nil
	}})
}

// Connections naming one network share it; spend is per account and day;
// a zero day is removed; faults fail the next calls.
func TestSharedNetworkAndControl(t *testing.T) {
	s := adstest.New()
	control := caller(open(t, s, "c1", `{"network":"n"}`), adstest.ControlRef)
	b := caller(open(t, s, "c2", `{"network":"n"}`), ads.ContractRef)
	for _, step := range []struct {
		op   string
		args map[string]any
	}{
		{"account", map[string]any{"id": "a1", "name": "One", "currency": "usd"}},
		{"account", map[string]any{"id": "a2", "name": "Two", "currency": "eur"}},
		{"campaign", map[string]any{"id": "c1", "name": "x", "account": "a1"}},
		{"campaign", map[string]any{"id": "c2", "name": "y", "account": "a2", "status": "paused"}},
		{"spend", map[string]any{"campaign": "c1", "day": "2026-12-03", "amount": "5.25"}},
		{"spend", map[string]any{"campaign": "c1", "day": "2026-12-01", "amount": "1"}},
		{"spend", map[string]any{"campaign": "c2", "day": "2026-12-01", "amount": "9"}},
	} {
		if _, err := control(step.op, step.args); err != nil {
			t.Fatalf("%s: %v", step.op, err)
		}
	}
	if _, err := control("campaign", map[string]any{"id": "c3", "name": "z", "account": "nope"}); contracttest.Code(err) != connectors.CodeNotFound {
		t.Fatalf("a campaign of no account: %v", err)
	}
	raw, err := b("spend.daily", map[string]any{"account": "a1", "from": "2026-12-01", "until": "2026-12-31"})
	if err != nil {
		t.Fatal(err)
	}
	var sp ads.Spend
	_ = json.Unmarshal(raw, &sp)
	if len(sp.Days) != 2 || sp.Days[0].Day != "2026-12-01" || sp.Days[1].Amount != "5.25" || sp.Days[1].CampaignName != "x" || sp.Days[1].Currency != "usd" {
		t.Fatalf("spend: %s", raw)
	}
	if _, err := control("spend", map[string]any{"campaign": "c1", "day": "2026-12-01", "amount": "0"}); err != nil {
		t.Fatal(err)
	}
	raw, _ = b("spend.daily", map[string]any{"account": "a1", "from": "2026-12-01", "until": "2026-12-01"})
	if !strings.Contains(string(raw), `"days":[]`) {
		t.Fatalf("a zero day stayed: %s", raw)
	}
	if _, err := b("spend.daily", map[string]any{"account": "a9", "from": "2026-12-01", "until": "2026-12-01"}); contracttest.Code(err) != connectors.CodeNotFound {
		t.Fatalf("unknown account: %v", err)
	}
	if _, err := control("fail", map[string]any{"operation": "spend.daily", "times": 2, "kind": "rateLimited"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := b("spend.daily", map[string]any{"account": "a1", "from": "2026-12-01", "until": "2026-12-01"}); contracttest.Code(err) != connectors.CodeRateLimited {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	raw, _ = control("state", map[string]any{})
	if !strings.Contains(string(raw), `"faults":[]`) || !strings.Contains(string(raw), `"status":"paused"`) {
		t.Fatalf("state: %s", raw)
	}
}

func TestMetadata(t *testing.T) {
	cs := []connectors.Contract{ads.Contract(), adstest.ControlContract()}
	for _, c := range cs {
		if probs := connectors.CheckContract(c); len(probs) > 0 {
			t.Fatalf("%s: %v", c.ID, probs)
		}
	}
	if probs := connectors.CheckType(adstest.Type(), func(ref string) (connectors.Contract, bool) {
		for _, c := range cs {
			if c.Ref() == ref {
				return c, true
			}
		}
		return connectors.Contract{}, false
	}); len(probs) > 0 {
		t.Fatalf("type: %v", probs)
	}
}
