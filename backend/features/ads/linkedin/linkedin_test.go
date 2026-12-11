package linkedin_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/ads/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ads/linkedin"
	"github.com/SgtFlame/foundation/backend/features/ads/linkedin/linkedinadssim"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
)

func setup(t *testing.T, token string) (*linkedinadssim.Server, contracttest.Caller) {
	t.Helper()
	sim := linkedinadssim.New()
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	raw, _ := json.Marshal(map[string]string{"accessToken": token})
	x, err := linkedin.Open(adapter.Connection{ID: "c1", Type: linkedin.TypeID, Tenant: 1, Settings: raw}, linkedin.Options{API: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return sim, func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		ctx := adapter.Context{Context: context.Background(), Contract: ads.ContractRef, Operation: op, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
		return x.Call(ctx, op, raw)
	}
}

func TestContractSuite(t *testing.T) {
	sim, call := setup(t, linkedinadssim.Token)
	contracttest.Run(t, call, contracttest.Options{Seed: func() (string, string, string, string, error) {
		sim.AddAccount(502840441, "Axiom", "USD")
		sim.AddAccount(502840442, "Other", "EUR")
		sim.AddAccount(502840443, "Third", "USD")
		sim.AddCampaign(502840441, 7001, "decision-makers", "ACTIVE")
		sim.AddCampaign(502840441, 7002, "retarget", "PAUSED")
		sim.AddCampaign(502840441, 7003, "old", "COMPLETED")
		sim.SetSpend(7001, "2026-12-01", "42.5", 5100, 87, 3)
		sim.SetSpend(7002, "2026-12-01", "0.0", 6, 0, 0)
		return "502840441", "7001", "2026-12-01", "42.50", nil
	}})
	for _, v := range sim.Versions {
		if v != linkedin.Version {
			t.Fatalf("LinkedIn-Version %q", v)
		}
	}
}

// Names come from the campaigns; conversions are external website
// conversions; urn ids are accepted; status words map.
func TestSpend(t *testing.T) {
	sim, call := setup(t, linkedinadssim.Token)
	sim.AddAccount(9, "Axiom", "USD")
	for _, c := range []int64{1, 2, 3} {
		sim.AddCampaign(9, c, "camp", []string{"ACTIVE", "ARCHIVED", "CANCELED"}[c-1])
		sim.SetSpend(c, "2026-11-30", "10.01", 100, 2, int(c))
	}
	raw, _ := call("campaigns.list", map[string]any{"account": "urn:li:sponsoredAccount:9"})
	if !strings.Contains(string(raw), `"status":"ended"`) || !strings.Contains(string(raw), `"status":"removed"`) {
		t.Fatalf("campaigns: %s", raw)
	}
	raw, err := call("spend.daily", map[string]any{"account": "9", "from": "2026-11-01", "until": "2026-12-15"})
	var sp ads.Spend
	_ = json.Unmarshal(raw, &sp)
	if err != nil || len(sp.Days) != 3 || sp.Days[0].CampaignName != "camp" || *sp.Days[2].Conversions != 3 || sp.Days[1].Amount != "10.01" || sp.Days[0].Day != "2026-11-30" {
		t.Fatalf("spend: %s %v", raw, err)
	}
}

func TestErrors(t *testing.T) {
	sim, call := setup(t, linkedinadssim.Token)
	sim.AddAccount(9, "A", "USD")
	code := contracttest.Code
	sim.Fail("analytics", 1, 429)
	if _, err := call("spend.daily", map[string]any{"account": "9", "from": "2026-12-01", "until": "2026-12-01"}); code(err) != connectors.CodeRateLimited {
		t.Fatalf("rate limit: %v", err)
	}
	sim.Fail("accounts", 1, 403)
	if _, err := call("accounts.list", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("no permission: %v", err)
	}
	if _, err := call("campaigns.list", map[string]any{"account": "8"}); code(err) != connectors.CodeNotFound {
		t.Fatalf("no account: %v", err)
	}
	sim.Expire()
	if _, err := call("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("expired: %v", err)
	}
	if _, err := linkedin.Open(adapter.Connection{Settings: json.RawMessage(`{}`)}, linkedin.Options{}); code(err) != connectors.CodeAuth {
		t.Fatalf("not signed in: %v", err)
	}
}

func TestMetadata(t *testing.T) {
	if probs := connectors.CheckType(linkedin.Type(), func(ref string) (connectors.Contract, bool) { return ads.Contract(), ref == ads.ContractRef }); len(probs) > 0 {
		t.Fatal(probs)
	}
}
