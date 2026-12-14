// Package contracttest is the suite every community.posts@1 type passes
// (forge 63m-1): the Community test server, and Hacker News against its
// simulator.
package contracttest

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/community"
	"github.com/SgtFlame/foundation/backend/features/connectors"
)

// Caller calls one community.posts operation of the type under test.
type Caller func(op string, args any) (json.RawMessage, error)

// Options say what the site under test holds. The suite reads only; the
// caller arranges the posts first.
type Options struct {
	// Launch is a Launch HN post's id, with LaunchWord a word of its title
	// or text that search finds it by, and Since a time before it.
	Launch, LaunchWord, Since string
	// Hiring is a Who is hiring story's id by Hirer, with at least
	// Companies direct replies (one per company), the first of which has
	// an outside link.
	Hiring, Hirer string
	Companies     int
	// Recent are the kinds and the number of posts recent gives since
	// Since: at least 3, so the suite pages at most two at a time (a page
	// may hold fewer: Hacker News gives the oldest remainder first).
	RecentKinds []string
	Recent      int
	// Missing is an id the site has no post for.
	Missing string
}

// Code is the connector error code of err, "" for another error.
func Code(err error) string {
	var ce *connectors.Error
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

// Run runs the suite: search finds the launch by a word and kind launch,
// newest first, every post complete; a search by author finds the hiring
// story; thread gives its replies as comments whose parent is the story,
// the first with a link; recent pages two at a time from since without
// gaps or repeats, oldest first, and a cursor given back reads nothing
// new; unknown kinds, bad times and bad cursors are invalid; a missing
// post is notFound.
func Run(t *testing.T, call Caller, o Options) {
	t.Helper()
	get := func(op string, args any, into any) {
		t.Helper()
		raw, err := call(op, args)
		if err != nil {
			t.Fatalf("%s %v: %v", op, args, err)
		}
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatalf("%s: the result does not read: %v (%s)", op, err, raw)
		}
	}
	complete := func(p community.Post) {
		t.Helper()
		if p.ID == "" || p.Site == "" || p.URL == "" || p.Author == "" || p.Kind == "" {
			t.Fatalf("an incomplete post: %+v", p)
		}
		if _, err := time.Parse(time.RFC3339, p.PostedAt); err != nil {
			t.Fatalf("postedAt %q: %v", p.PostedAt, err)
		}
		if community.CheckKinds([]string{p.Kind}) != nil {
			t.Fatalf("kind %q", p.Kind)
		}
	}

	var s community.SearchResult
	get("search", map[string]any{"query": o.LaunchWord, "kinds": []string{community.KindLaunch}, "since": o.Since}, &s)
	found := false
	for i, p := range s.Posts {
		complete(p)
		if p.Kind != community.KindLaunch {
			t.Fatalf("search kinds launch gave %s %q", p.Kind, p.Title)
		}
		if i > 0 && p.PostedAt > s.Posts[i-1].PostedAt {
			t.Fatalf("search not newest first: %s after %s", p.PostedAt, s.Posts[i-1].PostedAt)
		}
		found = found || p.ID == o.Launch
	}
	if !found {
		t.Fatalf("search %q did not find launch %s: %+v", o.LaunchWord, o.Launch, s.Posts)
	}

	get("search", map[string]any{"author": o.Hirer, "query": "hiring", "limit": 5}, &s)
	found = false
	for _, p := range s.Posts {
		complete(p)
		found = found || p.ID == o.Hiring
	}
	if !found {
		t.Fatalf("search by %s did not find %s: %+v", o.Hirer, o.Hiring, s.Posts)
	}

	var th community.ThreadResult
	get("thread", map[string]any{"id": o.Hiring}, &th)
	complete(th.Post)
	if th.Post.ID != o.Hiring || len(th.Replies) < o.Companies {
		t.Fatalf("thread %s: %s with %d replies", o.Hiring, th.Post.ID, len(th.Replies))
	}
	for _, r := range th.Replies {
		complete(r)
		if r.Kind != community.KindComment || r.Parent != o.Hiring {
			t.Fatalf("a depth-1 reply of %s: %+v", o.Hiring, r)
		}
	}
	if th.Replies[0].Link == "" || th.Replies[0].Text == "" {
		t.Fatalf("the first company's reply has no link or text: %+v", th.Replies[0])
	}
	if _, err := call("thread", map[string]any{"id": o.Missing}); Code(err) != connectors.CodeNotFound {
		t.Fatalf("thread %s: %v", o.Missing, err)
	}

	seen := map[string]bool{}
	var r community.RecentResult
	get("recent", map[string]any{"kinds": o.RecentKinds, "since": o.Since, "limit": 2}, &r)
	if len(r.Posts) == 0 || len(r.Posts) > 2 || !r.More || r.Cursor == "" {
		t.Fatalf("recent's first page of at most two: %+v", r)
	}
	all := []community.Post{}
	for page := 0; ; page++ {
		for _, p := range r.Posts {
			complete(p)
			if seen[p.ID] {
				t.Fatalf("recent gave %s twice", p.ID)
			}
			seen[p.ID] = true
			all = append(all, p)
		}
		if !r.More {
			break
		}
		if page > o.Recent {
			t.Fatal("recent never ends")
		}
		get("recent", map[string]any{"kinds": o.RecentKinds, "cursor": r.Cursor, "limit": 2}, &r)
	}
	if len(all) != o.Recent {
		t.Fatalf("recent since %s gave %d posts, want %d", o.Since, len(all), o.Recent)
	}
	for i := 1; i < len(all); i++ {
		if all[i].PostedAt < all[i-1].PostedAt {
			t.Fatalf("recent not oldest first: %s after %s", all[i].PostedAt, all[i-1].PostedAt)
		}
	}
	var again community.RecentResult
	get("recent", map[string]any{"kinds": o.RecentKinds, "cursor": r.Cursor}, &again)
	if len(again.Posts) != 0 || again.More {
		t.Fatalf("recent from the last cursor gave %+v", again)
	}

	for _, bad := range []map[string]any{
		{"kinds": []string{"tweet"}},
		{"kinds": []string{community.KindStory}, "since": "last week"},
		{"kinds": []string{community.KindStory}, "cursor": "nowhere"},
	} {
		if _, err := call("recent", bad); Code(err) != connectors.CodeInvalid {
			t.Fatalf("recent %v: %v", bad, err)
		}
	}
	if _, err := call("search", map[string]any{"kinds": []string{"tweet"}}); Code(err) != connectors.CodeInvalid {
		t.Fatalf("search of an unknown kind: %v", err)
	}
}
