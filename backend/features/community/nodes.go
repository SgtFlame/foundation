package community

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/retrieval"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// The nodes' and the tool's ids.
const (
	SearchNodeID = "community.search"
	RecentNodeID = "community.recent"
	ThreadNodeID = "community.thread"
	ToolID       = "community.search"
	// SourceID names community posts as citable segments.
	SourceID = "community"
)

// Call calls a community.posts@1 operation through the connector bus as
// the call's principal, on connection (Hacker News when empty), decoding
// its result into out.
func Call(args features.ServiceArgs, d connectors.Deps, connection, op string, in any, out any) *connectors.Error {
	if d.Dispatcher == nil {
		return connectors.Errorf(connectors.CodeUnavailable, "there is no connector bus here")
	}
	raw, _ := json.Marshal(in)
	res, e := d.Dispatcher.Call(args, connectors.Call{Contract: ContractRef, Operation: op, Connection: connection, Args: raw})
	if e != nil {
		return e
	}
	if err := json.Unmarshal(res, out); err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "the reply is not %s's result: %v", op, err)
	}
	return nil
}

func failure(e *connectors.Error) cognition.Values {
	return cognition.Values{"failure": map[string]any{"code": e.Code, "message": e.Message, "retryable": e.Retry}}
}

func asValue(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

func samplePost() map[string]any {
	return map[string]any{"id": "46250001", "site": "hackernews", "kind": "launch", "url": "https://news.ycombinator.com/item?id=46250001", "link": "https://acme.example",
		"title": "Launch HN: Acme (YC W26) – Invoices that chase themselves", "text": "Hi HN, I'm Jane, CTO of Acme. We help small agencies get paid on time.", "author": "janedoe", "postedAt": "2026-12-10T15:04:05Z", "points": 112, "replies": 48}
}

var failurePin = cognition.DataPin("failure", "Failure", "json", "Why it failed: {code, message, retryable}; rateLimited and unavailable are retryable")

func connectionPin() cognition.Pin {
	return optional(cognition.DataPin("connection", "Connection", "string", "A community.posts connection (the Community test server's); Hacker News when empty"))
}

// optional marks an input a graph may leave unconnected.
func optional(p cognition.Pin) cognition.Pin {
	p.Optional = true
	return p
}

func kindsOf(in cognition.Values) []string {
	v, err := cognition.Get[any](in, "kinds")
	if err != nil || v == nil {
		return nil
	}
	var out []string
	b, _ := json.Marshal(v)
	if json.Unmarshal(b, &out) != nil {
		if s, ok := v.(string); ok && s != "" {
			for _, k := range strings.Split(s, ",") {
				out = append(out, strings.TrimSpace(k))
			}
		}
	}
	return out
}

func str(in cognition.Values, id string) string {
	s, _ := cognition.Get[string](in, id)
	return s
}

func number(in cognition.Values, id string) int {
	n, _ := cognition.Get[float64](in, id)
	return int(n)
}

// ContributeNodes registers Search posts, Recent posts, Read thread and
// the community.search tool, all calling community.posts@1 through the
// bus.
func ContributeNodes(reg *extensions.Registry, deps func() connectors.Deps) {
	postsPin := cognition.DataPin("posts", "Posts", "json", "[{id, site, kind, url, link, title, text, author, postedAt, points, replies, parent}]")
	kindsPin := optional(cognition.DataPin("kinds", "Kinds", "json", `Kinds of post: ["launch","show","ask","story","job","comment"]; Search posts reads every kind but comments when empty, Recent posts needs one`))
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: SearchNodeID, Source: source, Order: 975}, Title: "Search posts", Category: "Web",
		External: true, Sample: cognition.Values{"posts": []any{samplePost()}, "cursor": ""},
		Description: "Searches public posts on a community site (Hacker News unless a connection is given; community.posts@1 search through the connector bus) by words, kinds, author and time, newest first, a page at a time. Launch HN posts are kind launch; the monthly Who is hiring thread is author whoishiring with the words who is hiring.",
		Example:     "Search posts for invoices among launch and show posts since the start of the month, then For each post Ask model whether the company behind it fits",
		Tags:        []string{"community", "hacker news", "prospecting", "search", "launches"},
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, ""),
				optional(cognition.DataPin("query", "Query", "string", "Words to look for; empty for every post")),
				kindsPin,
				optional(cognition.DataPin("since", "Since", "string", "Only posts from this time on, RFC 3339 or YYYY-MM-DD")),
				optional(cognition.DataPin("until", "Until", "string", "Only posts before this time")),
				optional(cognition.DataPin("author", "Author", "string", "Only posts by this handle")),
				optional(cognition.DataPin("cursor", "Cursor", "string", "The page to read, from the last search's cursor")),
				optional(cognition.DataPin("limit", "Limit", "number", "The most posts, 1 to 100; 30 when empty")),
				connectionPin()},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "Done"), cognition.ExecPin("error", "Error"), postsPin,
				cognition.DataPin("cursor", "Cursor", "string", "The next page's cursor; empty when there is none"), failurePin},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			a := SearchArgs{Query: str(in, "query"), Kinds: kindsOf(in), Since: str(in, "since"), Until: str(in, "until"), Author: str(in, "author"), Cursor: str(in, "cursor"), Limit: number(in, "limit")}
			var r SearchResult
			if e := Call(x.ServiceArgs, deps(), str(in, "connection"), "search", a, &r); e != nil {
				return failure(e), "error", nil
			}
			return cognition.Values{"posts": asValue(r.Posts), "cursor": r.Cursor}, cognition.Then, nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: RecentNodeID, Source: source, Order: 976}, Title: "Recent posts", Category: "Web",
		External: true, Sample: cognition.Values{"posts": []any{samplePost()}, "cursor": "1796915045:46250001", "more": false},
		Description: "Reads every post of the kinds given posted after a cursor (or since a time, else the last day) on a community site (Hacker News unless a connection is given; community.posts@1 recent through the connector bus), oldest first, a page at a time. Keep the cursor it gives (on the watch's record) and pass it next time to read on without gaps or repeats; more says more posts are waiting.",
		Example:     "Recent posts of kinds launch and show from the watch's cursor, then Update record to keep the new cursor and For each post triage it",
		Tags:        []string{"community", "hacker news", "prospecting", "watch", "launches"},
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, ""), kindsPin,
				optional(cognition.DataPin("since", "Since", "string", "Where to start without a cursor, RFC 3339 or YYYY-MM-DD")),
				optional(cognition.DataPin("cursor", "Cursor", "string", "The cursor the last read gave")),
				optional(cognition.DataPin("limit", "Limit", "number", "The most posts, 1 to 100; 30 when empty")),
				connectionPin()},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "Done"), cognition.ExecPin("error", "Error"), postsPin,
				cognition.DataPin("cursor", "Cursor", "string", "The cursor after the last post; keep it for next time"),
				cognition.DataPin("more", "More", "bool", "Whether more posts are waiting after the cursor"), failurePin},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			a := RecentArgs{Kinds: kindsOf(in), Since: str(in, "since"), Cursor: str(in, "cursor"), Limit: number(in, "limit")}
			var r RecentResult
			if e := Call(x.ServiceArgs, deps(), str(in, "connection"), "recent", a, &r); e != nil {
				return failure(e), "error", nil
			}
			return cognition.Values{"posts": asValue(r.Posts), "cursor": r.Cursor, "more": r.More}, cognition.Then, nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: ThreadNodeID, Source: source, Order: 977}, Title: "Read thread", Category: "Web",
		External: true, Sample: cognition.Values{"post": samplePost(), "replies": []any{map[string]any{"id": "46250077", "site": "hackernews", "kind": "comment", "url": "https://news.ycombinator.com/item?id=46250077", "title": "Launch HN: Acme (YC W26) – Invoices that chase themselves", "text": "We need exactly this for our studio.", "author": "sam_k", "postedAt": "2026-12-10T16:00:00Z", "parent": "46250001"}}},
		Description: "Reads a post with its replies on a community site (Hacker News unless a connection is given; community.posts@1 thread through the connector bus), to a depth: 1 gives its direct replies, which in a Who is hiring thread are one company each.",
		Example:     "Search posts by whoishiring for who is hiring with limit 1, then Read thread on its id and For each reply triage the company",
		Tags:        []string{"community", "hacker news", "hiring", "thread", "replies"},
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, ""),
				cognition.DataPin("id", "Post", "string", "The post's id"),
				optional(cognition.DataPin("depth", "Depth", "number", "How deep to read replies, 1 to 3; 1 when empty")),
				connectionPin()},
			Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "Done"), cognition.ExecPin("error", "Error"),
				cognition.DataPin("post", "Post", "json", "The post"),
				cognition.DataPin("replies", "Replies", "json", "Its replies, each before its own replies"), failurePin},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var r ThreadResult
			if e := Call(x.ServiceArgs, deps(), str(in, "connection"), "thread", ThreadArgs{ID: str(in, "id"), Depth: number(in, "depth")}, &r); e != nil {
				return failure(e), "error", nil
			}
			return cognition.Values{"post": asValue(r.Post), "replies": asValue(r.Replies)}, cognition.Then, nil
		},
	})
	tools.Tools.Register(reg, tools.Tool{
		Descriptor: extensions.Descriptor{ID: ToolID, Source: source}, Title: "Search community posts", Effect: tools.EffectRead,
		Description: "Searches public posts on Hacker News by words, kind, author and time, newest first: launches (Launch HN, often YC companies), Show HN, Ask HN, job posts, stories or replies. Use it to find companies that just launched, are hiring or are asking for a tool, and to cite what they said; each post is citable. A Who is hiring thread is author whoishiring with the words who is hiring. It reads only: nothing is posted.",
		Input: json.RawMessage(`{"type":"object","properties":{
  "query":{"type":"string","description":"Words to look for in titles and text"},
  "kinds":{"type":"array","items":{"type":"string","enum":["story","show","ask","launch","job","comment"]},"description":"Kinds of post; every kind but comment when left out"},
  "since":{"type":"string","description":"Only posts from this date on, YYYY-MM-DD or RFC 3339"},
  "until":{"type":"string","description":"Only posts before this date"},
  "author":{"type":"string","description":"Only posts by this handle"},
  "limit":{"type":"integer","minimum":1,"maximum":30,"description":"The most posts; 10 when left out"}}}`),
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[SearchArgs](call)
			if err != nil {
				return tools.Result{}, err
			}
			if a.Limit <= 0 {
				a.Limit = 10
			}
			a.Limit, a.Cursor = min(a.Limit, 30), ""
			var r SearchResult
			if e := Call(call.ServiceArgs, deps(), "", "search", a, &r); e != nil {
				return tools.Result{}, fmt.Errorf("%s: %s", e.Code, e.Message)
			}
			return SearchToolResult(r.Posts), nil
		},
	})
}

// siteNames are the sites' names as people say them.
var siteNames = map[string]string{"hackernews": "Hacker News"}

// SiteName is a site's name as people say it.
func SiteName(site string) string {
	if n := siteNames[site]; n != "" {
		return n
	}
	return site
}

// SearchToolResult is the community.search tool's result for posts: their
// fields (text cut to 2 KB each) and one citable segment per post.
func SearchToolResult(posts []Post) tools.Result {
	content := make([]map[string]any, 0, len(posts))
	segs := make([]retrieval.Scored, 0, len(posts))
	for _, p := range posts {
		text := clip(p.Text, 2<<10)
		content = append(content, map[string]any{"id": p.ID, "kind": p.Kind, "url": p.URL, "link": p.Link, "title": p.Title, "text": text, "author": p.Author, "postedAt": p.PostedAt, "points": p.Points, "replies": p.Replies})
		body := p.Title
		if text != "" {
			body += "\n\n" + text
		}
		segs = append(segs, retrieval.Scored{Segment: retrieval.Segment{SourceID: SourceID, ID: p.URL, Key: p.URL,
			Title: fmt.Sprintf("%s (%s on %s, %s)", p.Title, p.Author, SiteName(p.Site), dateOf(p.PostedAt)), Text: body, Location: retrieval.Location{Link: p.URL}}})
	}
	return tools.Result{Content: map[string]any{"posts": content}, Summary: fmt.Sprintf("Found %d community post%s", len(posts), plural(len(posts))), Segments: segs}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func dateOf(stamp string) string {
	if len(stamp) >= 10 {
		return stamp[:10]
	}
	return stamp
}

// clip keeps s within n bytes at a rune boundary, marking the cut.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + " …"
}
