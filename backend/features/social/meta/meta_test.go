package meta_test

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
	"github.com/SgtFlame/foundation/backend/features/social/meta"
	"github.com/SgtFlame/foundation/backend/features/social/meta/metasim"
)

func graph(t *testing.T, o metasim.Options) (*metasim.Server, *httptest.Server) {
	sim := metasim.New(o)
	srv := httptest.NewServer(sim)
	t.Cleanup(srv.Close)
	sim.SetBase(srv.URL)
	return sim, srv
}

func caller(t *testing.T, srv *httptest.Server, network, page, token string) contracttest.Caller {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"network": network, "page": page, "accessToken": token})
	x, err := meta.Open(adapter.Connection{ID: "c1", Type: meta.TypeID, Tenant: 1, Settings: raw}, meta.Options{Graph: srv.URL, Poll: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		ctx := adapter.Context{Context: context.Background(), Contract: social.ContractRef, Operation: op, Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}}
		return x.Call(ctx, op, raw)
	}
}

func engage(t *testing.T, sim *metasim.Server) func(string) error {
	return func(id string) error {
		if !sim.Engage(id, 2, 1, 0) {
			t.Fatalf("no post %s", id)
		}
		return nil
	}
}

// social.meta passes the suite on a Facebook Page.
func TestContractSuiteFacebook(t *testing.T) {
	sim, srv := graph(t, metasim.Options{})
	contracttest.Run(t, caller(t, srv, meta.Facebook, "", metasim.UserToken), contracttest.Options{Engage: engage(t, sim), Insights: func(day string, n int) error {
		sim.SetFollowers(day, n)
		return nil
	}})
}

// social.meta passes the suite on the Instagram account linked to the
// Page, containers still processing included: every post has an image,
// and Instagram cannot delete.
func TestContractSuiteInstagram(t *testing.T) {
	sim, srv := graph(t, metasim.Options{Processing: true})
	contracttest.Run(t, caller(t, srv, meta.Instagram, metasim.PageID, metasim.UserToken), contracttest.Options{Engage: engage(t, sim), ImageRequired: true, NoDelete: true, Insights: func(day string, n int) error {
		sim.SetFollowers(day, n)
		return nil
	}})
}

// Several images on Instagram are one carousel; on Facebook one post with
// the photos attached; the same key in one session publishes once.
func TestCarouselAndAttachments(t *testing.T) {
	sim, srv := graph(t, metasim.Options{})
	img := func(alt string) map[string]any {
		return map[string]any{"name": alt + ".png", "contentType": "image/png", "data": contracttest.PNG, "alt": alt}
	}
	ig := caller(t, srv, meta.Instagram, "", metasim.UserToken)
	raw, err := ig("post.create", map[string]any{"key": "k1", "text": "Fresh loaves", "images": []any{img("one"), img("two"), img("three")}})
	if err != nil {
		t.Fatal(err)
	}
	var p social.Post
	_ = json.Unmarshal(raw, &p)
	media := sim.Media()
	if len(media) != 1 || len(media[0].Photos) != 3 || media[0].Alts[2] != "three" || len(p.Images) != 3 || !strings.Contains(p.URL, "instagram.com/p/") {
		t.Fatalf("carousel: %+v %+v", media, p)
	}
	fb := caller(t, srv, meta.Facebook, "", metasim.UserToken)
	for range 2 {
		if _, err := fb("post.create", map[string]any{"key": "k2", "text": "Open late today", "images": []any{img("a"), img("b")}}); err != nil {
			t.Fatal(err)
		}
	}
	posts := sim.Posts()
	if len(posts) != 1 || len(posts[0].Photos) != 2 || posts[0].Alts[1] != "b" || posts[0].Message != "Open late today" {
		t.Fatalf("facebook post: %+v", posts)
	}
	var acct social.Account
	raw, _ = ig("account.check", map[string]any{})
	_ = json.Unmarshal(raw, &acct)
	if acct.Network != meta.Instagram || acct.Handle != metasim.IGUser || acct.MaxLength != meta.InstagramMaxLength {
		t.Fatalf("instagram account: %+v", acct)
	}
	var ins social.Insights
	raw, _ = ig("account.insights", map[string]any{"from": time.Now().UTC().AddDate(0, 0, -2).Format(time.DateOnly), "until": time.Now().UTC().Format(time.DateOnly)})
	_ = json.Unmarshal(raw, &ins)
	if len(ins.Unsupported) != 2 {
		t.Fatalf("instagram insights unsupported: %+v", ins)
	}
}

// Errors map to the contract's: an expired token is auth, a rate limit
// rateLimited, a Page without Instagram invalid, a Page not managed auth.
func TestErrors(t *testing.T) {
	sim, srv := graph(t, metasim.Options{NoInstagram: true})
	code := func(err error) string { return contracttest.Code(err) }
	if _, err := caller(t, srv, meta.Instagram, "", metasim.UserToken)("account.check", map[string]any{}); code(err) != connectors.CodeInvalid {
		t.Fatalf("no instagram: %v", err)
	}
	if _, err := caller(t, srv, meta.Facebook, "999", metasim.UserToken)("account.check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("another page: %v", err)
	}
	if _, err := caller(t, srv, meta.Facebook, "", "wrong")("check", map[string]any{}); code(err) != connectors.CodeAuth {
		t.Fatalf("bad token: %v", err)
	}
	fb := caller(t, srv, meta.Facebook, "", metasim.UserToken)
	sim.Fail("POST feed", 1, 400, 32)
	if _, err := fb("post.create", map[string]any{"key": "r", "text": "hi"}); code(err) != connectors.CodeRateLimited {
		t.Fatalf("rate limit: %v", err)
	}
	sim.Fail("POST feed", 1, 500, 2)
	if _, err := fb("post.create", map[string]any{"key": "r", "text": "hi"}); code(err) != connectors.CodeUnavailable {
		t.Fatalf("unavailable: %v", err)
	}
	sim.Expire()
	if _, err := fb("post.create", map[string]any{"key": "r", "text": "hi"}); code(err) != connectors.CodeAuth {
		t.Fatalf("expired: %v", err)
	}
	sim.Renew()
	if _, err := fb("post.create", map[string]any{"key": "r", "text": "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := meta.Open(adapter.Connection{Settings: json.RawMessage(`{"network":"facebook"}`)}, meta.Options{}); code(err) != connectors.CodeAuth {
		t.Fatalf("not signed in: %v", err)
	}
}
