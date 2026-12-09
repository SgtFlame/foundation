package mastodon_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/social"
	"github.com/SgtFlame/foundation/backend/features/social/contracttest"
	"github.com/SgtFlame/foundation/backend/features/social/mastodon"
	"github.com/SgtFlame/foundation/backend/features/social/mastodon/mastodonsim"
)

func instance(t *testing.T, o mastodonsim.Options) (*mastodonsim.Server, *httptest.Server) {
	sim := mastodonsim.New(o)
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	sim.SetBase(srv.URL)
	return sim, srv
}

func caller(t *testing.T, srv *httptest.Server, token string) contracttest.Caller {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"instance": srv.URL, "accessToken": token})
	x, err := mastodon.Open(adapter.Connection{ID: "c1", Type: mastodon.TypeID, Tenant: 1, Settings: raw}, mastodon.Options{Poll: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		ctx := adapter.Context{Context: context.Background(), Contract: social.ContractRef, Operation: op, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
		return x.Call(ctx, op, raw)
	}
}

// social.mastodon passes the suite against the pretend instance, images
// still processing included.
func TestContractSuite(t *testing.T) {
	sim, srv := instance(t, mastodonsim.Options{Processing: true})
	contracttest.Run(t, caller(t, srv, mastodonsim.Token), contracttest.Options{Engage: func(id string) error {
		if !sim.Engage(id, 2, 1, 0) {
			t.Fatalf("no status %s", id)
		}
		return nil
	}})
}

// The Idempotency-Key makes a retry from a new session (a restart) give
// the first status; a link counts 23 characters; errors map to the
// contract's.
func TestKeysLengthErrors(t *testing.T) {
	sim, srv := instance(t, mastodonsim.Options{MaxCharacters: 40})
	a, b := caller(t, srv, mastodonsim.Token), caller(t, srv, mastodonsim.Token)
	var p1, p2 social.Post
	raw, err := a("post.create", map[string]any{"key": "gtm-1", "text": "Launch"})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &p1)
	raw, _ = b("post.create", map[string]any{"key": "gtm-1", "text": "Launch"})
	_ = json.Unmarshal(raw, &p2)
	if p1.ID != p2.ID || len(sim.Statuses()) != 1 || !strings.HasSuffix(p1.URL, "/@axiom/"+p1.ID) {
		t.Fatalf("%+v %+v", p1, p2)
	}
	if mastodon.Length("see https://example.com/a/very/long/path/indeed") != 4+23 {
		t.Fatalf("length %d", mastodon.Length("see https://example.com/a/very/long/path/indeed"))
	}
	// 4 + 23 + 13 = 40 fits; one more character does not.
	if _, err := a("post.create", map[string]any{"key": "k2", "text": "see https://example.com/a/very/long/path 123456789012"}); err != nil {
		t.Fatalf("40 characters: %v", err)
	}
	if _, err := a("post.create", map[string]any{"key": "k3", "text": "see https://example.com/a/very/long/path 1234567890123"}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("41 characters: %v", err)
	}
	var acct social.Account
	raw, _ = a("account.check", map[string]any{})
	_ = json.Unmarshal(raw, &acct)
	if acct.Network != "mastodon" || !strings.HasPrefix(acct.Handle, "@axiom@127.0.0.1") || acct.MaxLength != 40 || acct.MaxImages != 4 {
		t.Fatalf("account %+v", acct)
	}
	if _, err := caller(t, srv, "wrong")("check", map[string]any{}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("a wrong token: %v", err)
	}
	sim.Fail("POST /api/v1/statuses", 1, http.StatusTooManyRequests)
	_, err = a("post.create", map[string]any{"key": "k4", "text": "later"})
	if e := connectors.AsError(err); e == nil || e.Code != connectors.CodeRateLimited || e.RetryAfterMs != 5000 {
		t.Fatalf("429: %v", err)
	}
	sim.Fail("GET /api/v1/statuses/:id", 1, http.StatusServiceUnavailable)
	if _, err := a("post.metrics", map[string]any{"ids": []string{p1.ID}}); contracttest.Code(err) != connectors.CodeUnavailable {
		t.Fatalf("503: %v", err)
	}
}

func TestMetadata(t *testing.T) {
	if probs := connectors.CheckType(mastodon.Type(), func(ref string) (connectors.Contract, bool) {
		return social.Contract(), ref == social.ContractRef
	}); len(probs) > 0 {
		t.Fatal(probs)
	}
}

// With MASTODON_INSTANCE and MASTODON_TOKEN set (and -run TestReal), the
// suite runs against the real account: it publishes and deletes posts.
func TestReal(t *testing.T) {
	inst, tok := os.Getenv("MASTODON_INSTANCE"), os.Getenv("MASTODON_TOKEN")
	if inst == "" || tok == "" {
		t.Skip("set MASTODON_INSTANCE and MASTODON_TOKEN to publish real posts")
	}
	contracttest.Run(t, caller(t, &httptest.Server{URL: inst}, tok), contracttest.Options{Key: fmt.Sprintf("ct-%d", time.Now().UnixNano())})
}

// account.insights gives today's followers from verify_credentials
// (forge 66d-1).
func TestInsightsFollowers(t *testing.T) {
	_, srv := instance(t, mastodonsim.Options{Followers: 77})
	today := time.Now().UTC().Format(time.DateOnly)
	raw, err := caller(t, srv, mastodonsim.Token)("account.insights", map[string]any{"from": today, "until": today})
	if err != nil {
		t.Fatal(err)
	}
	var ins social.Insights
	_ = json.Unmarshal(raw, &ins)
	if len(ins.Days) != 1 || ins.Days[0].Followers == nil || *ins.Days[0].Followers != 77 {
		t.Fatalf("insights gave %s", raw)
	}
}
