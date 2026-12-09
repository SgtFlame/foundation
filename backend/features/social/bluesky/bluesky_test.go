package bluesky_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/social"
	"github.com/SgtFlame/foundation/backend/features/social/bluesky"
	"github.com/SgtFlame/foundation/backend/features/social/bluesky/blueskysim"
	"github.com/SgtFlame/foundation/backend/features/social/contracttest"
)

func server(t *testing.T) (*blueskysim.Server, *httptest.Server) {
	sim := blueskysim.New()
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	return sim, srv
}

func session(t *testing.T, srv *httptest.Server, password string) *bluesky.Session {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"handle": blueskysim.Handle, "appPassword": password, "service": srv.URL})
	x, err := bluesky.Open(adapter.Connection{ID: "c1", Type: bluesky.TypeID, Tenant: 1, Settings: raw}, bluesky.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func caller(x *bluesky.Session) contracttest.Caller {
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		ctx := adapter.Context{Context: context.Background(), Contract: social.ContractRef, Operation: op, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
		return x.Call(ctx, op, raw)
	}
}

// social.bluesky passes the suite against the pretend server.
func TestContractSuite(t *testing.T) {
	sim, srv := server(t)
	contracttest.Run(t, caller(session(t, srv, blueskysim.Password)), contracttest.Options{Engage: func(id string) error {
		if !sim.Engage(id, blueskysim.Counts{Likes: 2, Reposts: 1}) {
			t.Fatalf("no post %s", id)
		}
		return nil
	}})
}

// A key names one record key, a valid TID, whatever session asks: a new
// session (a restart) publishing the same key gives the same post, and a
// failed create retried publishes once.
func TestKeyedAcrossSessions(t *testing.T) {
	sim, srv := server(t)
	tid := regexp.MustCompile(`^[234567abcdefghij][234567abcdefghijklmnopqrstuvwxyz]{12}$`)
	if a, b := bluesky.TID("gtm-1"), bluesky.TID("gtm-1"); a != b || !tid.MatchString(a) || a == bluesky.TID("gtm-2") {
		t.Fatalf("TID: %s %s", a, b)
	}
	sim.Fail("com.atproto.repo.createRecord", 1, http.StatusBadGateway)
	first := caller(session(t, srv, blueskysim.Password))
	if _, err := first("post.create", map[string]any{"key": "gtm-1", "text": "Launch"}); contracttest.Code(err) != connectors.CodeUnavailable {
		t.Fatalf("a 502: %v", err)
	}
	raw, err := first("post.create", map[string]any{"key": "gtm-1", "text": "Launch"})
	if err != nil {
		t.Fatal(err)
	}
	var a, b social.Post
	_ = json.Unmarshal(raw, &a)
	raw, err = caller(session(t, srv, blueskysim.Password))("post.create", map[string]any{"key": "gtm-1", "text": "Launch"})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &b)
	if a.ID != b.ID || len(sim.Posts()) != 1 || a.URL != "https://bsky.app/profile/axiom.test/post/"+bluesky.TID("gtm-1") {
		t.Fatalf("posts %+v %+v, stored %d", a, b, len(sim.Posts()))
	}
}

// Links and hashtags become facets the server accepts; an expired token is
// refreshed; a wrong password is auth; 429 is rateLimited with its wait.
func TestFacetsTokensErrors(t *testing.T) {
	sim, srv := server(t)
	call := caller(session(t, srv, blueskysim.Password))
	text := "Café launch 🎉 https://axiom.test/launch. #Axiom #2026x"
	if _, err := call("post.create", map[string]any{"key": "f1", "text": text}); err != nil {
		t.Fatal(err)
	}
	f := bluesky.Facets(text)
	if len(f) != 3 {
		t.Fatalf("facets: %v", f)
	}
	sim.ExpireTokens()
	if _, err := call("account.check", map[string]any{}); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
	if sim.Calls["com.atproto.server.refreshSession"] != 1 {
		t.Fatalf("refreshed %d times", sim.Calls["com.atproto.server.refreshSession"])
	}
	if _, err := caller(session(t, srv, "wrong"))("check", map[string]any{}); contracttest.Code(err) != connectors.CodeAuth {
		t.Fatalf("a wrong password: %v", err)
	}
	sim.Fail("app.bsky.feed.getPosts", 1, http.StatusTooManyRequests)
	_, err := call("post.metrics", map[string]any{"ids": []string{"at://x/app.bsky.feed.post/abc"}})
	if e := connectors.AsError(err); e == nil || e.Code != connectors.CodeRateLimited || e.RetryAfterMs != 3000 {
		t.Fatalf("429: %v", err)
	}
	if _, err := call("post.delete", map[string]any{"id": "at://did:plc:other/app.bsky.feed.post/abc"}); contracttest.Code(err) != connectors.CodeInvalid {
		t.Fatalf("someone else's post: %v", err)
	}
}

func TestMetadata(t *testing.T) {
	if probs := connectors.CheckType(bluesky.Type(), func(ref string) (connectors.Contract, bool) {
		return social.Contract(), ref == social.ContractRef
	}); len(probs) > 0 {
		t.Fatal(probs)
	}
}

// With BLUESKY_HANDLE and BLUESKY_APP_PASSWORD set (and -run TestReal),
// the suite runs against the real account: it publishes and deletes posts.
func TestReal(t *testing.T) {
	h, pw := os.Getenv("BLUESKY_HANDLE"), os.Getenv("BLUESKY_APP_PASSWORD")
	if h == "" || pw == "" {
		t.Skip("set BLUESKY_HANDLE and BLUESKY_APP_PASSWORD to publish real posts")
	}
	raw, _ := json.Marshal(map[string]string{"handle": h, "appPassword": pw})
	x, err := bluesky.Open(adapter.Connection{ID: "real", Type: bluesky.TypeID, Tenant: 1, Settings: raw}, bluesky.Options{})
	if err != nil {
		t.Fatal(err)
	}
	contracttest.Run(t, caller(x), contracttest.Options{Key: fmt.Sprintf("ct-%d", time.Now().UnixNano())})
}

// account.insights gives today's followers from the profile, and says the
// other counts are not given (forge 66d-1).
func TestInsightsFollowers(t *testing.T) {
	sim, srv := server(t)
	sim.Followers = 321
	today := time.Now().UTC().Format(time.DateOnly)
	raw, err := caller(session(t, srv, blueskysim.Password))("account.insights", map[string]any{"from": today, "until": today})
	if err != nil {
		t.Fatal(err)
	}
	var ins social.Insights
	_ = json.Unmarshal(raw, &ins)
	if len(ins.Days) != 1 || ins.Days[0].Followers == nil || *ins.Days[0].Followers != 321 || len(ins.Unsupported) != 4 {
		t.Fatalf("insights gave %s", raw)
	}
}
