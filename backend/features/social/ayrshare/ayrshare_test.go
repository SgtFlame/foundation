package ayrshare_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/social"
	"github.com/SgtFlame/foundation/backend/features/social/ayrshare"
	"github.com/SgtFlame/foundation/backend/features/social/ayrshare/ayrsharesim"
	"github.com/SgtFlame/foundation/backend/features/social/contracttest"
)

func service(t *testing.T, o ayrsharesim.Options) (*ayrsharesim.Server, *httptest.Server) {
	sim := ayrsharesim.New(o)
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	sim.SetBase(srv.URL)
	return sim, srv
}

func caller(t *testing.T, srv *httptest.Server, profile, key string) contracttest.Caller {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"network": ayrshare.LinkedIn, "profileKey": profile, "apiKey": key})
	x, err := ayrshare.Open(adapter.Connection{ID: "c1", Type: ayrshare.TypeID, Tenant: 1, Settings: raw}, ayrshare.Options{API: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		ctx := adapter.Context{Context: context.Background(), Contract: social.ContractRef, Operation: op, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
		return x.Call(ctx, op, raw)
	}
}

// social.ayrshare passes the suite on a client's LinkedIn company page.
func TestContractSuite(t *testing.T) {
	sim, srv := service(t, ayrsharesim.Options{})
	contracttest.Run(t, caller(t, srv, ayrsharesim.ProfileKey, ayrsharesim.APIKey), contracttest.Options{Engage: func(id string) error {
		if !sim.Engage(id, 2, 1, 0) {
			t.Fatalf("no post %s", id)
		}
		return nil
	}})
}

// Images go up to Ayrshare's media store and attach with their
// descriptions; the key reaches Ayrshare as the idempotency key, and a
// key Ayrshare already used that this session does not know is a
// conflict, never a second post.
func TestImagesAndKeys(t *testing.T) {
	sim, srv := service(t, ayrsharesim.Options{})
	call := caller(t, srv, "", ayrsharesim.APIKey)
	img := func(alt string) map[string]any {
		return map[string]any{"name": alt + ".png", "contentType": "image/png", "data": contracttest.PNG, "alt": alt}
	}
	raw, err := call("post.create", map[string]any{"key": "gtm-7", "text": "Our new sourdough", "images": []any{img("loaf"), img("crumb")}})
	if err != nil {
		t.Fatal(err)
	}
	var p social.Post
	_ = json.Unmarshal(raw, &p)
	stored, ok := sim.Post(p.ID)
	if !ok || stored.Key != "gtm-7" || len(stored.Media) != 2 || len(stored.Alts) != 2 || stored.Alts[1] != "crumb" {
		t.Fatalf("stored %+v from %s", stored, raw)
	}
	if p.URL == "" || len(p.Images) != 2 || p.Images[0].Alt != "loaf" {
		t.Fatalf("post %+v", p)
	}
	other := caller(t, srv, "", ayrsharesim.APIKey)
	if _, err := other("post.create", map[string]any{"key": "gtm-7", "text": "Our new sourdough"}); contracttest.Code(err) != connectors.CodeConflict {
		t.Fatalf("a used key in a new session: %v, want conflict", err)
	}
	if n := sim.Calls["POST /api/post"]; n != 2 {
		t.Fatalf("%d posts sent", n)
	}
}

// Followers are today's, from a company page or a personal profile.
func TestInsightsFollowers(t *testing.T) {
	for _, personal := range []bool{false, true} {
		sim, srv := service(t, ayrsharesim.Options{Personal: personal})
		sim.SetFollowers(4210)
		call := caller(t, srv, ayrsharesim.ProfileKey, ayrsharesim.APIKey)
		today := time.Now().UTC().Format(time.DateOnly)
		raw, err := call("account.insights", map[string]any{"from": time.Now().UTC().AddDate(0, 0, -6).Format(time.DateOnly), "until": today})
		if err != nil {
			t.Fatal(err)
		}
		var ins social.Insights
		_ = json.Unmarshal(raw, &ins)
		if len(ins.Days) != 1 || ins.Days[0].Day != today || ins.Days[0].Followers == nil || *ins.Days[0].Followers != 4210 {
			t.Fatalf("personal %v: %s", personal, raw)
		}
	}
}

// Refusals map to the contract's errors.
func TestErrors(t *testing.T) {
	_, srv := service(t, ayrsharesim.Options{})
	if _, err := caller(t, srv, "", "wrong")("account.check", map[string]any{}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("a wrong key: %v", err)
	}
	if _, err := caller(t, srv, "nobody", ayrsharesim.APIKey)("account.check", map[string]any{}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("an unknown profile: %v", err)
	}
	_, unlinked := service(t, ayrsharesim.Options{NotLinked: true})
	if _, err := caller(t, unlinked, "", ayrsharesim.APIKey)("account.check", map[string]any{}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("no LinkedIn linked: %v", err)
	}
	sim, srv2 := service(t, ayrsharesim.Options{})
	call := caller(t, srv2, "", ayrsharesim.APIKey)
	sim.Fail("POST /api/post", 1, 429, "Too many requests")
	if _, err := call("post.create", map[string]any{"key": "k", "text": "hi"}); contracttest.Code(err) != connectors.CodeRateLimited {
		t.Fatalf("429: %v", err)
	}
	sim.Fail("POST /api/post", 1, 500, "Internal Server Error")
	if _, err := call("post.create", map[string]any{"key": "k", "text": "hi"}); contracttest.Code(err) != connectors.CodeUnavailable {
		t.Fatalf("500: %v", err)
	}
	if _, err := call("post.create", map[string]any{"key": "k", "text": "hi"}); err != nil {
		t.Fatalf("after the failures: %v", err)
	}
}

// The type passes the connector metadata check.
func TestType(t *testing.T) {
	if problems := connectors.CheckType(ayrshare.Type(), func(ref string) (connectors.Contract, bool) { return social.Contract(), ref == social.ContractRef }); len(problems) > 0 {
		t.Fatal(problems)
	}
}

// With AYRSHARE_API_KEY (and AYRSHARE_PROFILE_KEY for a User Profile) set
// and -run TestReal, the suite runs against the real Ayrshare account's
// linked LinkedIn page: it publishes and deletes posts.
func TestReal(t *testing.T) {
	key := os.Getenv("AYRSHARE_API_KEY")
	if key == "" {
		t.Skip("set AYRSHARE_API_KEY to publish real LinkedIn posts")
	}
	contracttest.Run(t, caller(t, &httptest.Server{URL: "https://api.ayrshare.com"}, os.Getenv("AYRSHARE_PROFILE_KEY"), key), contracttest.Options{Key: fmt.Sprintf("ct-%d", time.Now().UnixNano())})
}
