package hackernews_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/community"
	"github.com/SgtFlame/foundation/backend/features/community/contracttest"
	"github.com/SgtFlame/foundation/backend/features/community/hackernews"
	"github.com/SgtFlame/foundation/backend/features/community/hackernews/hnsim"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/web"
	"github.com/SgtFlame/foundation/backend/features/web/read"
)

// options read the simulator through the real guarded fetcher (allowed
// to reach it) and read texts in this process, as the child would.
func options(sim *hnsim.Sim) hackernews.Options {
	f := web.NewFetcher(web.Memory(), web.ParseHosts(sim.Host()))
	f.Gap = time.Millisecond
	return hackernews.Options{
		Base: sim.URL(),
		Get: func(ctx context.Context, tenant uint64, u string) ([]byte, *connectors.Error) {
			r, e := f.API(ctx, tenant, u)
			return r.Body, e
		},
		Text: func(ctx context.Context, snippets []string) ([]read.Fragment, error) {
			b, _ := json.Marshal(snippets)
			out, err := read.Read(read.Input{Kind: read.KindFragments, URL: "https://news.ycombinator.com/", Body: b})
			return out.Fragments, err
		},
		Now: func() time.Time { return time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC) },
	}
}

func caller(t *testing.T, o hackernews.Options) contracttest.Caller {
	ctx := adapter.Context{Context: context.Background(), Args: features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{TenantID: 1}}, Contract: community.ContractRef}
	sess, err := hackernews.Impl(func() hackernews.Options { return o }).Open(ctx, adapter.Connection{})
	if err != nil {
		t.Fatal(err)
	}
	return func(op string, args any) (json.RawMessage, error) {
		raw, _ := json.Marshal(args)
		c := ctx
		c.Operation = op
		return sess.Call(c, op, raw)
	}
}

func id(n int64) string { return strconv.FormatInt(n, 10) }

func TestContractSuite(t *testing.T) {
	sim := hnsim.New()
	defer sim.Close()
	call := caller(t, options(sim))
	contracttest.Run(t, call, contracttest.Options{Launch: id(hnsim.LaunchID), LaunchWord: "invoices", Since: "2026-12-10",
		Hiring: id(hnsim.HiringID), Hirer: hackernews.Hirer, Companies: 3, RecentKinds: []string{community.KindLaunch, community.KindShow, community.KindAsk}, Recent: 3, Missing: "1"})
	for _, ua := range sim.UserAgents {
		if !strings.HasPrefix(ua, "AxiomResearch/") {
			t.Fatalf("a request as %q", ua)
		}
	}
}

// Posts carry HN's fields as the contract says: kinds from titles and
// tags, text read from HN's HTML, a reply's first outside link, replies
// counted, and a thread to depth 2 nesting the reply's reply after it.
func TestPosts(t *testing.T) {
	sim := hnsim.New()
	defer sim.Close()
	call := caller(t, options(sim))
	var s community.SearchResult
	raw, err := call("search", map[string]any{"since": "2026-12-09"})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &s)
	kinds := []string{}
	for _, p := range s.Posts {
		kinds = append(kinds, p.Kind)
	}
	if strings.Join(kinds, ",") != "ask,show,launch,job" {
		t.Fatalf("kinds %v", kinds)
	}
	l := s.Posts[2]
	if l.Text != "Hi HN, I'm Jane, CTO of Acme, with my co-founder Sam.\nWe help small agencies get paid on time." || l.Link != "https://acme.example" || l.Points != 112 || l.Replies != 1 || l.URL != hackernews.ItemURL+id(hnsim.LaunchID) || l.Site != "hackernews" {
		t.Fatalf("%+v", l)
	}
	var th community.ThreadResult
	raw, _ = call("thread", map[string]any{"id": id(hnsim.HiringID), "depth": 2})
	_ = json.Unmarshal(raw, &th)
	if len(th.Replies) != 4 || th.Replies[0].Link != "https://brightloop.example/jobs" || th.Replies[1].Parent != th.Replies[0].ID || th.Replies[1].Story != id(hnsim.HiringID) || th.Replies[0].Title != th.Post.Title || th.Post.Replies != 3 {
		t.Fatalf("%+v", th)
	}
	if !strings.HasPrefix(th.Replies[0].Text, "Brightloop | Head of Sales | Remote (US) | https://brightloop.example/jo...\nWe are 12 people") {
		t.Fatalf("%q", th.Replies[0].Text)
	}
	raw, _ = call("search", map[string]any{"kinds": []string{"comment"}, "query": "clinics"})
	_ = json.Unmarshal(raw, &s)
	if len(s.Posts) != 1 || s.Posts[0].Kind != "comment" || s.Posts[0].Title != th.Post.Title || s.Posts[0].Parent != id(hnsim.HiringID) {
		t.Fatalf("%+v", s.Posts)
	}
	// recent with nothing given reads the last day
	var r community.RecentResult
	raw, _ = call("recent", map[string]any{"kinds": []string{"job", "launch"}})
	_ = json.Unmarshal(raw, &r)
	if len(r.Posts) != 1 || r.Posts[0].Kind != "launch" {
		t.Fatalf("%+v", r)
	}
}

// Past what HN Search pages through, recent narrows its window and still
// reads every post in order.
func TestRecentNarrows(t *testing.T) {
	sim := hnsim.New()
	defer sim.Close()
	start := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 2100; i++ {
		sim.Add(hnsim.Item{Type: "story", Author: "a", Title: "Show HN: thing " + strconv.Itoa(i), At: start.Add(time.Duration(i) * time.Minute)})
	}
	call := caller(t, options(sim))
	seen, cursor := 0, ""
	last := ""
	for n := 0; n < 200; n++ {
		args := map[string]any{"kinds": []string{"show"}, "limit": 100}
		if cursor == "" {
			args["since"] = "2026-12-05"
		} else {
			args["cursor"] = cursor
		}
		raw, err := call("recent", args)
		if err != nil {
			t.Fatal(err)
		}
		var r community.RecentResult
		_ = json.Unmarshal(raw, &r)
		for _, p := range r.Posts {
			if p.PostedAt < last {
				t.Fatalf("out of order: %s after %s", p.PostedAt, last)
			}
			last = p.PostedAt
			if strings.HasPrefix(p.Title, "Show HN: thing ") {
				seen++
			}
		}
		cursor = r.Cursor
		if !r.More {
			break
		}
	}
	if seen != 2100 {
		t.Fatalf("read %d of 2100", seen)
	}
}

func TestMetadata(t *testing.T) {
	if p := connectors.CheckType(hackernews.Type(), func(ref string) (connectors.Contract, bool) {
		return community.Contract(), ref == community.ContractRef
	}); len(p) > 0 {
		t.Fatal(p)
	}
}
