package google_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/ads/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ads/google"
	"github.com/SgtFlame/foundation/backend/features/ads/google/googlesim"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
)

func setup(t *testing.T, settings map[string]string) (*googlesim.Server, contracttest.Caller) {
	t.Helper()
	sim := googlesim.New()
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	raw, _ := json.Marshal(settings)
	x, err := google.Open(adapter.Connection{ID: "c1", Type: google.TypeID, Tenant: 1, Settings: raw}, google.Options{API: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return sim, func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		ctx := adapter.Context{Context: context.Background(), Contract: ads.ContractRef, Operation: op, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
		return x.Call(ctx, op, raw)
	}
}

var good = map[string]string{"accessToken": googlesim.Token, "developerToken": googlesim.DevToken}

// ads.google passes the suite; cost_micros reads back exactly.
func TestContractSuite(t *testing.T) {
	sim, call := setup(t, good)
	contracttest.Run(t, call, contracttest.Options{Seed: func() (string, string, string, string, error) {
		sim.AddAccount("1112223333", "Axiom", "USD", "America/Chicago", false)
		sim.AddCampaign("1112223333", "901", "launch-week", "ENABLED")
		sim.AddCampaign("1112223333", "902", "brand", "PAUSED")
		sim.SetSpend("901", "2026-12-01", 42_500_000, 5100, 87, 2.6)
		sim.SetSpend("902", "2026-12-01", 1_234_567, 10, 1, 0)
		sim.SetSpend("901", "2026-12-02", 0, 3, 0, 0)
		return "1112223333", "901", "2026-12-01", "42.50", nil
	}})
}

// Managers are left out; a client reached through a manager needs
// login-customer-id; days are paged, ordered and exact; ids with dashes
// work; status words map.
func TestAccountsAndSpend(t *testing.T) {
	sim, call := setup(t, map[string]string{"accessToken": googlesim.Token, "developerToken": googlesim.DevToken, "loginCustomerId": "999-000-1111"})
	sim.AddAccount("9990001111", "Agency MCC", "USD", "America/New_York", true)
	sim.AddAccount("1112223333", "Axiom", "USD", "America/Chicago", false)
	sim.ViaManager("1112223333", "9990001111")
	sim.AddCampaign("1112223333", "901", "launch-week", "ENABLED")
	sim.AddCampaign("1112223333", "903", "old", "REMOVED")
	for i, d := range []string{"2026-12-03", "2026-12-01", "2026-12-02"} {
		sim.SetSpend("901", d, int64(i+1)*1_000_000+5, 100, 3, 0)
	}
	raw, err := call("accounts.list", map[string]any{})
	if err != nil || string(raw) != `{"accounts":[{"id":"1112223333","name":"Axiom","currency":"usd","zone":"America/Chicago"}]}` {
		t.Fatalf("accounts: %s %v", raw, err)
	}
	raw, _ = call("campaigns.list", map[string]any{"account": "111-222-3333"})
	if !strings.Contains(string(raw), `"status":"removed"`) || !strings.Contains(string(raw), `"status":"active"`) {
		t.Fatalf("campaigns: %s", raw)
	}
	raw, err = call("spend.daily", map[string]any{"account": "111-222-3333", "from": "2026-12-01", "until": "2026-12-31"})
	var sp ads.Spend
	_ = json.Unmarshal(raw, &sp)
	if err != nil || len(sp.Days) != 3 || sp.Days[0].Day != "2026-12-01" || sp.Days[0].Amount != "2.000005" || sp.Days[2].Amount != "1.000005" || *sp.Days[1].Clicks != 3 {
		t.Fatalf("spend: %s %v", raw, err)
	}
	for _, seen := range sim.Seen {
		if seen != googlesim.DevToken+"|9990001111" {
			t.Fatalf("headers %q", seen)
		}
	}
	if _, err := call("spend.daily", map[string]any{"account": "act_1", "from": "2026-12-01", "until": "2026-12-01"}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("not a customer id: %v", err)
	}
}

func TestErrors(t *testing.T) {
	sim, call := setup(t, good)
	sim.AddAccount("1", "A", "EUR", "", false)
	code := contracttest.Code
	sim.Fail("search", 1, 429)
	if _, err := call("campaigns.list", map[string]any{"account": "1"}); code(err) != connectors.CodeRateLimited {
		t.Fatalf("rate limit: %v", err)
	}
	sim.Fail("list", 1, 500)
	if _, err := call("check", map[string]any{}); code(err) != connectors.CodeUnavailable {
		t.Fatalf("unavailable: %v", err)
	}
	sim.Expire()
	if _, err := call("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("expired: %v", err)
	}
	sim.Renew()
	_, bad := setup(t, map[string]string{"accessToken": googlesim.Token, "developerToken": "nope"})
	if _, err := bad("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("bad developer token: %v", err)
	}
	if _, err := google.Open(adapter.Connection{Settings: json.RawMessage(`{"accessToken":"x"}`)}, google.Options{}); code(err) != connectors.CodeAuth {
		t.Fatalf("no developer token: %v", err)
	}
}

func TestMetadata(t *testing.T) {
	if probs := connectors.CheckType(google.Type(), func(ref string) (connectors.Contract, bool) { return ads.Contract(), ref == ads.ContractRef }); len(probs) > 0 {
		t.Fatal(probs)
	}
}
