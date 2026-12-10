package x_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/social"
	"github.com/SgtFlame/foundation/backend/features/social/contracttest"
	"github.com/SgtFlame/foundation/backend/features/social/x"
	"github.com/SgtFlame/foundation/backend/features/social/x/xsim"
)

func api(t *testing.T) (*xsim.Server, *httptest.Server) {
	sim := xsim.New()
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	return sim, srv
}

func caller(t *testing.T, srv *httptest.Server, token string) contracttest.Caller {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"accessToken": token})
	s, err := x.Open(adapter.Connection{ID: "c1", Type: x.TypeID, Tenant: 1, Settings: raw}, x.Options{API: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		ctx := adapter.Context{Context: context.Background(), Contract: social.ContractRef, Operation: op, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
		return s.Call(ctx, op, raw)
	}
}

// social.x passes the suite.
func TestContractSuite(t *testing.T) {
	sim, srv := api(t)
	contracttest.Run(t, caller(t, srv, xsim.Token), contracttest.Options{Engage: func(id string) error {
		if !sim.Engage(id, 2, 1) {
			t.Fatalf("no post %s", id)
		}
		return nil
	}})
}

// Images go up with their descriptions; a link counts 23; metrics carry
// link clicks for the account's own posts and fall back to public ones
// when another's post is among them; insights give followers today.
func TestPostsMetricsInsights(t *testing.T) {
	sim, srv := api(t)
	call := caller(t, srv, xsim.Token)
	img := func(alt string) map[string]any {
		return map[string]any{"name": alt + ".png", "contentType": "image/png", "data": contracttest.PNG, "alt": alt}
	}
	link := "https://example.com/" + strings.Repeat("a", 300)
	raw, err := call("post.create", map[string]any{"key": "k1", "text": "Fresh loaves " + link, "images": []any{img("one"), img("two")}})
	if err != nil {
		t.Fatal(err)
	}
	var p social.Post
	_ = json.Unmarshal(raw, &p)
	posts := sim.Posts()
	if len(posts) != 1 || len(posts[0].Media) != 2 || posts[0].Alts[1] != "two" || p.URL != "https://x.com/"+xsim.Username+"/status/"+p.ID {
		t.Fatalf("posts: %+v %+v", posts, p)
	}
	sim.Engage(p.ID, 3, 1)
	var m struct {
		Metrics []social.Metrics
		Missing []string
	}
	raw, _ = call("post.metrics", map[string]any{"ids": []string{p.ID, "404"}})
	_ = json.Unmarshal(raw, &m)
	if len(m.Metrics) != 1 || m.Metrics[0].Clicks == nil || *m.Metrics[0].Clicks != 1 || *m.Metrics[0].Likes != 3 || len(m.Missing) != 1 {
		t.Fatalf("metrics: %s", raw)
	}
	sim.AddPost("99", "someone", "not ours")
	m.Metrics, m.Missing = nil, nil
	raw, err = call("post.metrics", map[string]any{"ids": []string{p.ID, "99"}})
	_ = json.Unmarshal(raw, &m)
	if err != nil || len(m.Metrics) != 2 || m.Metrics[0].Clicks != nil {
		t.Fatalf("public metrics: %s %v", raw, err)
	}
	if _, err := call("post.create", map[string]any{"key": "k2", "text": strings.Repeat("字", 141)}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("141 CJK characters: %v", err)
	}
	if _, err := call("post.create", map[string]any{"key": "k3", "text": "Fresh loaves " + link}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("duplicate: %v", err)
	}
	sim.SetFollowers(4321)
	today := time.Now().UTC().Format(time.DateOnly)
	var ins social.Insights
	raw, _ = call("account.insights", map[string]any{"from": today, "until": today})
	_ = json.Unmarshal(raw, &ins)
	if len(ins.Days) != 1 || *ins.Days[0].Followers != 4321 {
		t.Fatalf("insights: %s", raw)
	}
	var acct social.Account
	raw, _ = call("account.check", map[string]any{})
	_ = json.Unmarshal(raw, &acct)
	if acct.Handle != "@"+xsim.Username || acct.MaxImages != 4 || acct.MaxLength != 280 {
		t.Fatalf("account: %+v", acct)
	}
}

func TestWeighted(t *testing.T) {
	for in, want := range map[string]int{"hello": 5, "日本": 4, "see https://example.com/very/long/path ok": 4 + 23 + 3, "😀": 2} {
		if got := x.Weighted(in); got != want {
			t.Errorf("%q: %d, want %d", in, got, want)
		}
	}
}

// Errors map to the contract's: an expired token is auth, spent credits
// rateLimited and not retryable, a rate limit rateLimited with when.
func TestErrors(t *testing.T) {
	sim, srv := api(t)
	code := contracttest.Code
	if _, err := caller(t, srv, "wrong")("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("bad token: %v", err)
	}
	call := caller(t, srv, xsim.Token)
	sim.Fail("create", 1, 429)
	_, err := call("post.create", map[string]any{"key": "r", "text": "hi"})
	if ce, ok := err.(*connectors.Error); !ok || ce.Code != connectors.CodeRateLimited || ce.RetryAfterMs < 1000 {
		t.Fatalf("rate limit: %#v", err)
	}
	sim.Fail("create", 1, 503)
	if _, err := call("post.create", map[string]any{"key": "r", "text": "hi"}); code(err) != connectors.CodeUnavailable {
		t.Fatalf("unavailable: %v", err)
	}
	sim.Broke(true)
	_, err = call("post.create", map[string]any{"key": "r", "text": "hi"})
	if ce, ok := err.(*connectors.Error); !ok || ce.Code != connectors.CodeRateLimited || ce.Retryable() {
		t.Fatalf("credits: %#v", err)
	}
	sim.Broke(false)
	sim.Expire()
	if _, err := call("post.create", map[string]any{"key": "r", "text": "hi"}); code(err) != connectors.CodeAuth {
		t.Fatalf("expired: %v", err)
	}
	sim.Renew()
	if _, err := call("post.create", map[string]any{"key": "r", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Open(adapter.Connection{Settings: json.RawMessage(`{}`)}, x.Options{}); code(err) != connectors.CodeAuth {
		t.Fatalf("not signed in: %v", err)
	}
}
