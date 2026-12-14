// Package community reads what people post in public on community sites
// (forge 63m-1, documentation Community.md): the contract
// community.posts@1 (search posts, read recent posts from a cursor, read
// a thread), Hacker News as the in-process type community.hackernews
// (community/hackernews), the Community test server
// (community/communitytest), the Search posts, Recent posts and Read
// thread nodes and the community.search tool. Every type passes
// community/contracttest.
//
// Nothing here posts, comments, votes or messages, and people's profiles
// are not read: a post's author is only the handle it was posted under.
package community

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// The contract's reference.
const (
	ContractID  = "community.posts"
	ContractRef = "community.posts@1"
	source      = "community"
)

// The kinds of post.
const (
	KindStory   = "story"   // a link or text post
	KindShow    = "show"    // Show HN: something someone made
	KindAsk     = "ask"     // Ask HN: a question to the community
	KindLaunch  = "launch"  // Launch HN: a (YC) company launching
	KindJob     = "job"     // a job post
	KindComment = "comment" // a reply
)

// Kinds are every kind, in the order they are listed.
var Kinds = []string{KindStory, KindShow, KindAsk, KindLaunch, KindJob, KindComment}

// Limits of a page of posts.
const (
	DefaultLimit = 30
	MaxLimit     = 100
	MaxDepth     = 3
	// MaxReplies caps the replies a thread gives.
	MaxReplies = 1000
)

// Post is one post on a community site.
type Post struct {
	ID       string `json:"id"`
	Site     string `json:"site"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Link     string `json:"link,omitempty"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	Author   string `json:"author"`
	PostedAt string `json:"postedAt"`
	Points   int    `json:"points,omitempty"`
	Replies  int    `json:"replies,omitempty"`
	Parent   string `json:"parent,omitempty"`
	// Story is a reply's top post, when the site says.
	Story string `json:"story,omitempty"`
}

// SearchArgs are search's arguments.
type SearchArgs struct {
	Query  string   `json:"query,omitempty"`
	Kinds  []string `json:"kinds,omitempty"`
	Since  string   `json:"since,omitempty"`
	Until  string   `json:"until,omitempty"`
	Author string   `json:"author,omitempty"`
	Cursor string   `json:"cursor,omitempty"`
	Limit  int      `json:"limit,omitempty"`
}

// SearchResult is search's result: posts newest first, and the cursor of
// the next page ("" when there is none).
type SearchResult struct {
	Posts  []Post `json:"posts"`
	Cursor string `json:"cursor,omitempty"`
}

// RecentArgs are recent's arguments.
type RecentArgs struct {
	Kinds  []string `json:"kinds"`
	Since  string   `json:"since,omitempty"`
	Cursor string   `json:"cursor,omitempty"`
	Limit  int      `json:"limit,omitempty"`
}

// RecentResult is recent's result: posts after the cursor, oldest first,
// the cursor after the last of them (kept by a watch for its next call)
// and whether more are waiting.
type RecentResult struct {
	Posts  []Post `json:"posts"`
	Cursor string `json:"cursor"`
	More   bool   `json:"more"`
}

// ThreadArgs are thread's arguments.
type ThreadArgs struct {
	ID    string `json:"id"`
	Depth int    `json:"depth,omitempty"`
}

// ThreadResult is thread's result: the post and its replies to the depth
// asked, each before its own replies, siblings in the site's order.
type ThreadResult struct {
	Post    Post   `json:"post"`
	Replies []Post `json:"replies"`
}

// Check helpers shared by every type, so they refuse alike.

// Limit is a page's size: DefaultLimit when 0, at most MaxLimit.
func Limit(n int) int {
	if n <= 0 {
		return DefaultLimit
	}
	return min(n, MaxLimit)
}

// Depth is a thread's depth: 1 when 0, at most MaxDepth.
func Depth(n int) int {
	if n <= 0 {
		return 1
	}
	return min(n, MaxDepth)
}

// CheckKinds refuses a kind the contract does not know.
func CheckKinds(kinds []string) error {
	for _, k := range kinds {
		ok := false
		for _, x := range Kinds {
			ok = ok || x == k
		}
		if !ok {
			return connectors.Errorf(connectors.CodeInvalid, "%q is not a kind of post; the kinds are %s", k, strings.Join(Kinds, ", "))
		}
	}
	return nil
}

// Time reads an RFC 3339 time or a date (YYYY-MM-DD); the zero time for "".
func Time(field, s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, connectors.Errorf(connectors.CodeInvalid, "%s %q is not a time like 2026-12-01T09:00:00Z or a date like 2026-12-01", field, s)
}

// Stamp is a time as a post's postedAt.
func Stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Cursor is a place in a site's posts by time: the last post seen's time
// and id. A recent call returns posts after it.
type Cursor struct {
	At time.Time
	ID int64
}

// String gives the cursor as recent's cursor: "<unix>:<id>".
func (c Cursor) String() string { return fmt.Sprintf("%d:%d", c.At.Unix(), c.ID) }

// After tells whether a post at t with id comes after the cursor.
func (c Cursor) After(t time.Time, id int64) bool {
	return t.Unix() > c.At.Unix() || (t.Unix() == c.At.Unix() && id > c.ID)
}

// ParseCursor reads recent's cursor, else the time since (the zero
// cursor when both are empty).
func ParseCursor(cursor, since string) (Cursor, error) {
	if cursor == "" {
		t, err := Time("since", since)
		if !t.IsZero() {
			t = t.Add(-time.Second) // a post at since itself is after the cursor
		}
		return Cursor{At: t}, err
	}
	a, b, ok := strings.Cut(cursor, ":")
	at, err1 := strconv.ParseInt(a, 10, 64)
	id, err2 := strconv.ParseInt(b, 10, 64)
	if !ok || err1 != nil || err2 != nil {
		return Cursor{}, connectors.Errorf(connectors.CodeInvalid, "%q is not a cursor recent gave", cursor)
	}
	return Cursor{At: time.Unix(at, 0).UTC(), ID: id}, nil
}

// TitleKind is a story's kind from its title on Hacker News and sites
// like it: Show HN, Ask HN and Launch HN prefixes; otherwise "".
func TitleKind(title string) string {
	t := strings.ToLower(strings.TrimSpace(title))
	switch {
	case strings.HasPrefix(t, "launch hn"):
		return KindLaunch
	case strings.HasPrefix(t, "show hn"):
		return KindShow
	case strings.HasPrefix(t, "ask hn"):
		return KindAsk
	}
	return ""
}

func obj(props string, required ...string) json.RawMessage {
	r := ""
	if len(required) > 0 {
		b, _ := json.Marshal(required)
		r = `,"required":` + string(b)
	}
	return json.RawMessage(`{"type":"object","properties":{` + props + `}` + r + `}`)
}

// PostSchema is a post's JSON Schema.
const PostSchema = `{"type":"object","description":"One post on a community site","properties":{
  "id":{"type":"string","description":"The site's id of the post"},
  "site":{"type":"string","description":"The site, e.g. hackernews"},
  "kind":{"type":"string","enum":["story","show","ask","launch","job","comment"],"description":"story: a link or text post; show: someone showing what they made (Show HN); ask: a question (Ask HN); launch: a company launching (Launch HN); job: a job post; comment: a reply"},
  "url":{"type":"string","description":"The post's own page on the site"},
  "link":{"type":"string","description":"The outside address a story points to, often the company's site; for a reply, the first outside link in its text"},
  "title":{"type":"string","description":"Its title; a reply's is its story's"},
  "text":{"type":"string","description":"Its text as plain text, paragraphs on their own lines"},
  "author":{"type":"string","description":"The handle it was posted under"},
  "postedAt":{"type":"string","description":"When it was posted, RFC 3339"},
  "points":{"type":"integer","description":"Its points (votes), when the site gives them"},
  "replies":{"type":"integer","description":"How many replies it has, when the site gives it"},
  "parent":{"type":"string","description":"A reply's parent post"},
  "story":{"type":"string","description":"A reply's top post"}},"required":["id","site","kind","url","title","text","author","postedAt"]}`

const kindsProp = `"kinds":{"type":"array","items":{"type":"string","enum":["story","show","ask","launch","job","comment"]},"description":"The kinds of post to include; every kind but comment when left out"}`

// Contract is community.posts@1.
func Contract() connectors.Contract {
	errs := []string{connectors.CodeNotFound, connectors.CodeInvalid, connectors.CodeUnavailable, connectors.CodeRateLimited, connectors.CodeRefused}
	posts := `"posts":{"type":"array","items":` + PostSchema + `,"description":"The posts"}`
	ex := `{"id":"46250001","site":"hackernews","kind":"launch","url":"https://news.ycombinator.com/item?id=46250001","link":"https://acme.example","title":"Launch HN: Acme (YC W26) – Invoices that chase themselves","text":"Hi HN, I'm Jane, CTO of Acme. We help small agencies get paid on time.","author":"janedoe","postedAt":"2026-12-10T15:04:05Z","points":112,"replies":48}`
	return connectors.Contract{
		ID: ContractID, Version: 1,
		Meta: connectors.Meta{Title: "Community posts", Description: "Reads what people and companies post in public on a community site (Hacker News first): search posts by words, kind, author and time; read every post since a cursor a watch keeps; read a post with its replies, such as a monthly Who is hiring thread whose top replies are one company each. A post is a launch, a Show HN, a question, a job, a story or a reply, with its own page, the outside link it points to, its plain text, its author's handle and when it was posted. Read only: it never posts, votes or reads people's profiles.", Tags: []string{"community", "hacker news", "prospecting", "research", "posts", "launches", "hiring"}},
		Operations: []connectors.Operation{
			{
				ID: "search", Title: "Search posts", Description: "Posts matching words, kinds, an author and a time range, newest first, a page at a time (cursor gives the next page). Launch HN posts are kind launch; a Who is hiring thread is found with author whoishiring and the words who is hiring.",
				Effect: connectors.EffectRead,
				Args: obj(`"query":{"type":"string","description":"Words to look for in titles and text"},
  ` + kindsProp + `,
  "since":{"type":"string","description":"Only posts from this time on, RFC 3339 or YYYY-MM-DD"},
  "until":{"type":"string","description":"Only posts before this time, RFC 3339 or YYYY-MM-DD"},
  "author":{"type":"string","description":"Only posts by this handle"},
  "cursor":{"type":"string","description":"The cursor of the page to read, from the last result"},
  "limit":{"type":"integer","minimum":1,"maximum":100,"description":"The most posts in the page; 30 when left out"}`),
				Result: obj(posts+`,
  "cursor":{"type":"string","description":"The next page's cursor; empty when there is none"}`, "posts"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"query":"invoices","kinds":["launch","show"],"since":"2026-12-01"}`), Result: json.RawMessage(`{"posts":[` + ex + `]}`)}},
				Errors:   errs,
			},
			{
				ID: "recent", Title: "Recent posts", Description: "Every post of the kinds asked posted after a cursor (or since a time), oldest first, a page at a time: keep the cursor it returns and pass it next time to read on without gaps or repeats. more is true when more posts are waiting.",
				Effect: connectors.EffectRead,
				Args: obj(`"kinds":{"type":"array","items":{"type":"string","enum":["story","show","ask","launch","job","comment"]},"description":"The kinds of post to read"},
  "since":{"type":"string","description":"Where to start when there is no cursor, RFC 3339 or YYYY-MM-DD; the last day when both are left out"},
  "cursor":{"type":"string","description":"The cursor the last call returned"},
  "limit":{"type":"integer","minimum":1,"maximum":100,"description":"The most posts in the page; 30 when left out"}`, "kinds"),
				Result: obj(posts+`,
  "cursor":{"type":"string","description":"The cursor after the last post returned; pass it next time"},
  "more":{"type":"boolean","description":"Whether more posts are waiting after the cursor"}`, "posts", "cursor", "more"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"kinds":["launch","show"],"since":"2026-12-10T00:00:00Z"}`), Result: json.RawMessage(`{"posts":[` + ex + `],"cursor":"1796915045:46250001","more":false}`)}},
				Errors:   errs,
			},
			{
				ID: "thread", Title: "Read a thread", Description: "A post with its replies to a depth (1: its direct replies, as a Who is hiring thread needs; at most 3), each reply before its own replies.",
				Effect: connectors.EffectRead,
				Args: obj(`"id":{"type":"string","description":"The post's id"},
  "depth":{"type":"integer","minimum":1,"maximum":3,"description":"How deep to read replies; 1 when left out"}`, "id"),
				Result: obj(`"post":`+PostSchema+`,
  "replies":{"type":"array","items":`+PostSchema+`,"description":"Its replies, each before its own replies"}`, "post", "replies"),
				Examples: []connectors.Example{{Args: json.RawMessage(`{"id":"46250001"}`), Result: json.RawMessage(`{"post":` + ex + `,"replies":[{"id":"46250077","site":"hackernews","kind":"comment","url":"https://news.ycombinator.com/item?id=46250077","title":"Launch HN: Acme (YC W26) – Invoices that chase themselves","text":"We need exactly this for our studio.","author":"sam_k","postedAt":"2026-12-10T16:00:00Z","parent":"46250001","story":"46250001"}]}`)}},
				Errors:   errs,
			},
		},
	}
}

// Contribute registers community.posts@1.
func Contribute(reg *extensions.Registry) {
	connectors.ContributeBuiltins(reg, source, []connectors.Contract{Contract()}, nil)
}
