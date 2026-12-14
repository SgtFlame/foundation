package enrichtest_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/enrichment"
	"github.com/SgtFlame/foundation/backend/features/enrichment/contracttest"
	"github.com/SgtFlame/foundation/backend/features/enrichment/enrichtest"
)

func open(t *testing.T, s *enrichtest.Server, account string) (contracttest.Caller, contracttest.Caller) {
	t.Helper()
	ctx := adapter.Context{Context: context.Background(), Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
	sess, err := s.Impl().Open(ctx, adapter.Connection{ID: "c1", Type: enrichtest.TypeID, Tenant: 1, Settings: json.RawMessage(`{"account":"` + account + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(contract string) contracttest.Caller {
		return func(op string, args any) (json.RawMessage, error) {
			raw, _ := json.Marshal(args)
			c := ctx
			c.Contract, c.Operation = contract, op
			return sess.Call(c, op, raw)
		}
	}
	return mk(enrichment.ContractRef), mk(enrichtest.ControlRef)
}

func TestContractSuite(t *testing.T) {
	call, _ := open(t, enrichtest.New(), "a")
	contracttest.Run(t, call, contracttest.Options{Email: "ada@northwind.test", Name: "Ada Byron", Domain: "northwind.test",
		UnknownEmail: "nobody@elsewhere.test", UnknownDomain: "elsewhere.test", Valid: "grace@northwind.test", Invalid: "nobody@northwind.test"})
}

type state struct {
	Calls   []enrichtest.Call
	Credits float64
	People  []enrichment.Person
	Faults  []struct{ Operation string }
}

// A repeated key is answered from the first and not charged; what is not
// found costs nothing; added people are found; faults fail the next calls;
// accounts are apart.
func TestControl(t *testing.T) {
	s := enrichtest.New()
	call, ctl := open(t, s, "a")
	if _, err := ctl("addPerson", map[string]any{"name": "Lee Park", "email": "Lee@CopperKettle.test", "title": "Owner", "company": map[string]any{"name": "Copper Kettle", "domain": "copperkettle.test"}}); err != nil {
		t.Fatal(err)
	}
	var p enrichment.PersonResult
	raw, err := call("person.enrich", map[string]any{"key": "k1", "name": "Lee Park", "domain": "https://www.copperkettle.test/about"})
	_ = json.Unmarshal(raw, &p)
	if err != nil || !p.Found || p.Person.Email != "lee@copperkettle.test" || p.Person.Company.Name != "Copper Kettle" {
		t.Fatal(p, err)
	}
	_, _ = call("person.enrich", map[string]any{"key": "k1", "name": "Lee Park", "domain": "copperkettle.test"})
	_, _ = call("company.enrich", map[string]any{"key": "k2", "domain": "nowhere.test"})
	_, _ = call("email.verify", map[string]any{"key": "k3", "email": "x@catchall.test"})
	if _, err := ctl("fail", map[string]any{"operation": "company.enrich", "kind": "rateLimited"}); err != nil {
		t.Fatal(err)
	}
	if _, err := call("company.enrich", map[string]any{"key": "k4", "domain": "northwind.test"}); contracttest.Code(err) != connectors.CodeRateLimited {
		t.Fatal(err)
	}
	var st state
	raw, _ = ctl("state", map[string]any{})
	_ = json.Unmarshal(raw, &st)
	if len(st.Calls) != 4 || !st.Calls[1].Repeat || st.Calls[1].Cost != 0 || st.Calls[2].Found || st.Credits != enrichtest.CostPerson+enrichtest.CostVerify || len(st.People) != 5 || len(st.Faults) != 0 {
		t.Fatalf("%+v", st)
	}
	other, otherCtl := open(t, s, "b")
	_, _ = other("company.enrich", map[string]any{"key": "k2", "domain": "northwind.test"})
	raw, _ = otherCtl("state", map[string]any{})
	_ = json.Unmarshal(raw, &st)
	if len(st.Calls) != 1 || !st.Calls[0].Found || len(st.People) != 4 {
		t.Fatalf("account b: %+v", st)
	}
}

func TestMetadata(t *testing.T) {
	for _, c := range []connectors.Contract{enrichment.Contract(), enrichtest.ControlContract()} {
		if p := connectors.CheckContract(c); len(p) > 0 {
			t.Fatal(c.ID, p)
		}
	}
	if p := connectors.CheckType(enrichtest.Type(), func(ref string) (connectors.Contract, bool) {
		switch ref {
		case enrichment.ContractRef:
			return enrichment.Contract(), true
		case enrichtest.ControlRef:
			return enrichtest.ControlContract(), true
		}
		return connectors.Contract{}, false
	}); len(p) > 0 {
		t.Fatal(p)
	}
}

// The seeded domains take mail through Resolver; others ask the next one.
func TestResolver(t *testing.T) {
	r := enrichtest.Resolver(enrichment.StaticMX{"example.com": {"mx.example.com"}})
	for email, want := range map[string]string{"ada@northwind.test": enrichment.Valid, "x@example.com": enrichment.Valid, "x@nowhere.test": enrichment.Invalid} {
		if v := enrichment.VerifyEmail(context.Background(), r, email); v.Status != want {
			t.Errorf("%s: %s (%s), want %s", email, v.Status, v.Reason, want)
		}
	}
}
