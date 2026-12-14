package linkedin_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/social"
	"github.com/SgtFlame/foundation/backend/features/social/contracttest"
	"github.com/SgtFlame/foundation/backend/features/social/linkedin"
	"github.com/SgtFlame/foundation/backend/features/social/linkedin/linkedinsim"
)

func api(t *testing.T, o linkedinsim.Options) (*linkedinsim.Server, *httptest.Server) {
	sim := linkedinsim.New(o)
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	sim.SetBase(srv.URL)
	return sim, srv
}

func caller(t *testing.T, srv *httptest.Server, token string) contracttest.Caller {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"accessToken": token})
	x, err := linkedin.Open(adapter.Connection{ID: "c1", Type: linkedin.TypeID, Tenant: 1, Settings: raw}, linkedin.Options{API: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		ctx := adapter.Context{Context: context.Background(), Contract: social.ContractRef, Operation: op, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
		return x.Call(ctx, op, raw)
	}
}

// social.linkedin passes the suite as an ordinary app (no counts), and
// as one allowed to read posts.
func TestContractSuite(t *testing.T) {
	_, srv := api(t, linkedinsim.Options{})
	contracttest.Run(t, caller(t, srv, linkedinsim.Token), contracttest.Options{})
	_, srv = api(t, linkedinsim.Options{ReadPosts: true})
	contracttest.Run(t, caller(t, srv, linkedinsim.Token), contracttest.Options{Key: "read"})
}

// Several images are one multiImage post with their descriptions; the
// text goes as little text; the same key publishes once.
func TestImagesAndText(t *testing.T) {
	sim, srv := api(t, linkedinsim.Options{})
	call := caller(t, srv, linkedinsim.Token)
	img := func(alt string) map[string]any {
		return map[string]any{"name": alt + ".png", "contentType": "image/png", "data": contracttest.PNG, "alt": alt}
	}
	for range 2 {
		if _, err := call("post.create", map[string]any{"key": "k1", "text": "Spring launch (v2) #Axiom @team", "images": []any{img("one"), img("two")}}); err != nil {
			t.Fatal(err)
		}
	}
	posts := sim.Posts()
	if len(posts) != 1 || len(posts[0].Images) != 2 || posts[0].Alts[1] != "two" {
		t.Fatalf("posts: %+v", posts)
	}
	if want := `Spring launch \(v2\) {hashtag|\#|Axiom} \@team`; posts[0].Commentary != want {
		t.Fatalf("commentary %q, want %q", posts[0].Commentary, want)
	}
	if _, err := call("post.create", map[string]any{"key": "k2", "text": "webp", "images": []any{map[string]any{"name": "a.webp", "contentType": "image/webp", "data": contracttest.PNG}}}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("webp: %v", err)
	}
	var ins social.Insights
	raw, _ := call("account.insights", map[string]any{"from": "2026-12-01", "until": "2026-12-02"})
	_ = json.Unmarshal(raw, &ins)
	if len(ins.Days) != 0 || len(ins.Unsupported) != len(social.InsightFields) {
		t.Fatalf("insights: %+v", ins)
	}
}

func TestLittleText(t *testing.T) {
	for in, want := range map[string]string{
		"plain":            "plain",
		"#tag at start":    `{hashtag|\#|tag} at start`,
		"a#b not a tag":    `a\#b not a tag`,
		"x_y *z* ~w~ |p|":  `x\_y \*z\* \~w\~ \|p\|`,
		"see <a> [b] {c}":  `see \<a\> \[b\] \{c\}`,
		"back\\slash":      `back\\slash`,
		"#café and #2026!": `{hashtag|\#|café} and {hashtag|\#|2026}!`,
	} {
		if got := linkedin.LittleText(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Errors map to the contract's: a revoked token is auth, a rate limit
// rateLimited, a failure unavailable, no token auth.
func TestErrors(t *testing.T) {
	sim, srv := api(t, linkedinsim.Options{})
	code := contracttest.Code
	if _, err := caller(t, srv, "wrong")("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("bad token: %v", err)
	}
	call := caller(t, srv, linkedinsim.Token)
	sim.Fail("create", 1, 429)
	if _, err := call("post.create", map[string]any{"key": "r", "text": "hi"}); code(err) != connectors.CodeRateLimited {
		t.Fatalf("rate limit: %v", err)
	}
	sim.Fail("create", 1, 500)
	if _, err := call("post.create", map[string]any{"key": "r", "text": "hi"}); code(err) != connectors.CodeUnavailable {
		t.Fatalf("unavailable: %v", err)
	}
	sim.Expire()
	if _, err := call("post.create", map[string]any{"key": "r", "text": "hi"}); code(err) != connectors.CodeAuth {
		t.Fatalf("expired: %v", err)
	}
	if _, err := call("post.metrics", map[string]any{"ids": []string{"urn:li:share:1"}}); code(err) != connectors.CodeAuth {
		t.Fatalf("expired metrics: %v", err)
	}
	sim.Renew()
	if _, err := call("post.create", map[string]any{"key": "r", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := linkedin.Open(adapter.Connection{Settings: json.RawMessage(`{}`)}, linkedin.Options{}); code(err) != connectors.CodeAuth {
		t.Fatalf("not signed in: %v", err)
	}
}
