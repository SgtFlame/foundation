package meta_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ads"
	"github.com/SgtFlame/foundation/backend/features/ads/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ads/meta"
	"github.com/SgtFlame/foundation/backend/features/ads/meta/metaadssim"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
)

func setup(t *testing.T, token string) (*metaadssim.Server, contracttest.Caller) {
	t.Helper()
	sim := metaadssim.New()
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	sim.SetBase(srv.URL)
	raw, _ := json.Marshal(map[string]string{"accessToken": token})
	x, err := meta.Open(adapter.Connection{ID: "c1", Type: meta.TypeID, Tenant: 1, Settings: raw}, meta.Options{API: srv.URL})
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
	sim, call := setup(t, metaadssim.Token)
	contracttest.Run(t, call, contracttest.Options{Seed: func() (string, string, string, string, error) {
		sim.AddAccount("555", "Axiom ads", "USD", "America/Los_Angeles")
		sim.AddAccount("556", "Other", "EUR", "Europe/Berlin")
		sim.AddAccount("557", "Third", "USD", "")
		sim.AddCampaign("555", "120001", "spring-launch", "ACTIVE")
		sim.AddCampaign("555", "120002", "retargeting", "PAUSED")
		sim.AddCampaign("555", "120003", "old", "ARCHIVED")
		sim.SetSpend("120001", "2026-12-01", "42.5", 5100, 87, map[string]int{"offsite_conversion.fb_pixel_lead": 2, "link_click": 87})
		sim.SetSpend("120002", "2026-12-01", "3.17", 300, 4, nil)
		sim.SetSpend("120003", "2026-12-01", "0", 0, 0, nil)
		return "555", "120001", "2026-12-01", "42.50", nil
	}})
}

// Pages are followed; act_ is accepted; conversions count only conversion
// actions; a day without actions leaves conversions out.
func TestPagingAndConversions(t *testing.T) {
	sim, call := setup(t, metaadssim.Token)
	sim.AddAccount("555", "Axiom ads", "USD", "")
	for i, c := range []string{"1", "2", "3"} {
		sim.AddCampaign("555", c, "c"+c, []string{"ACTIVE", "PAUSED", "DELETED"}[i])
		sim.SetSpend(c, "2026-12-0"+c, "1.25", 10, 1, map[string]int{"lead": i, "post_engagement": 9})
	}
	sim.SetSpend("1", "2026-12-04", "5", 10, 1, nil)
	raw, _ := call("campaigns.list", map[string]any{"account": "act_555"})
	if strings.Count(string(raw), `"id"`) != 3 || !strings.Contains(string(raw), `"status":"removed"`) {
		t.Fatalf("campaigns: %s", raw)
	}
	raw, err := call("spend.daily", map[string]any{"account": "act_555", "from": "2026-12-01", "until": "2026-12-31"})
	var sp ads.Spend
	_ = json.Unmarshal(raw, &sp)
	if err != nil || len(sp.Days) != 4 || *sp.Days[2].Conversions != 2 || sp.Days[3].Conversions != nil || sp.Days[0].Amount != "1.25" || sp.Days[0].Currency != "usd" {
		t.Fatalf("spend: %s %v", raw, err)
	}
}

func TestErrors(t *testing.T) {
	sim, call := setup(t, metaadssim.Token)
	sim.AddAccount("555", "A", "USD", "")
	code := contracttest.Code
	sim.Fail("insights", 1, 17)
	if _, err := call("spend.daily", map[string]any{"account": "555", "from": "2026-12-01", "until": "2026-12-01"}); code(err) != connectors.CodeRateLimited {
		t.Fatalf("throttled: %v", err)
	}
	sim.Fail("campaigns", 1, 1)
	if _, err := call("campaigns.list", map[string]any{"account": "555"}); code(err) != connectors.CodeUnavailable {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := call("campaigns.list", map[string]any{"account": "999"}); code(err) != connectors.CodeNotFound {
		t.Fatalf("no account: %v", err)
	}
	sim.Expire()
	if _, err := call("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("expired: %v", err)
	}
	if _, err := meta.Open(adapter.Connection{Settings: json.RawMessage(`{}`)}, meta.Options{}); code(err) != connectors.CodeAuth {
		t.Fatalf("not signed in: %v", err)
	}
}

func TestMetadata(t *testing.T) {
	if probs := connectors.CheckType(meta.Type(), func(ref string) (connectors.Contract, bool) { return ads.Contract(), ref == ads.ContractRef }); len(probs) > 0 {
		t.Fatal(probs)
	}
}
