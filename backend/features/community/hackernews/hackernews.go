// Package hackernews is Hacker News as a community.posts@1 type (forge
// 63m-1): community.hackernews, needing no connection and no key, served
// in process.
//
// It reads HN Search, the Hacker News search API by Algolia that HN's own
// search uses (hn.algolia.com/api/v1): search is search_by_date with the
// kinds as tags (story, show_hn, ask_hn, job, comment), numericFilters on
// created_at_i and the author as author_<handle>; recent pages forward
// from a cursor by reading the oldest page of what came after it; thread
// is items/<id>, the whole tree in one request. Launch HN is a story whose
// title starts so, and a Who is hiring thread is the latest story by
// whoishiring. HN's official Firebase API (hacker-news.firebaseio.com)
// answers one item per request, which at a polite second per request is
// too slow for a 500-reply thread, so it is not used.
//
// Every request goes through the web feature's guarded fetcher (Get: the
// address checked, robots.txt honoured, a turn per host shared across
// processes, AxiomResearch as the user agent), and HN's HTML texts are
// read in the web reader's child process (Text). Nothing is posted.
//
// Tests run against hackernews/hnsim, never hn.algolia.com.
package hackernews

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features/community"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/web/read"
)

// TypeID is the connector type; SiteName what its posts give as site.
const (
	TypeID   = "community.hackernews"
	SiteName = "hackernews"
	// BaseURL is HN Search.
	BaseURL = "https://hn.algolia.com/api/v1"
	// ItemURL is a post's own page on Hacker News.
	ItemURL = "https://news.ycombinator.com/item?id="
	// Hirer is the account that posts the monthly Who is hiring threads.
	Hirer = "whoishiring"
)

// Type is community.hackernews.
func Type() connectors.Type {
	return connectors.Type{
		ID: TypeID, Contracts: []string{community.ContractRef}, Source: connectors.SourceBuiltin, NoConnection: true,
		Meta: connectors.Meta{Title: "Hacker News", Description: "Reads Hacker News through HN Search, the public search API HN's own search uses (no key, no account): stories, Show HN, Ask HN, Launch HN (YC companies launching), job posts and replies, searched by words, kind, author and time, read forward from a cursor, or as a thread such as the monthly Who is hiring, whose top replies are one company each. Politely: robots.txt honoured, one request at a time, as AxiomResearch. Read only.", Tags: []string{"community", "hacker news", "y combinator", "launches", "hiring", "prospecting"}},
	}
}

// Getter reads one JSON answer of the API as tenant's research does.
type Getter func(ctx context.Context, tenant uint64, u string) ([]byte, *connectors.Error)

// Texter reads HTML snippets as plain text and links (the web reader's
// child process in a server).
type Texter func(ctx context.Context, snippets []string) ([]read.Fragment, error)

// Options are the type's dependencies: Base HN Search's address (BaseURL
// when empty), Get the guarded fetcher's API read, Text the reader, Now
// the clock (time.Now when nil).
type Options struct {
	Base string
	Get  Getter
	Text Texter
	Now  func() time.Time
}

func (o Options) base() string {
	if o.Base != "" {
		return strings.TrimRight(o.Base, "/")
	}
	return BaseURL
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

// Impl is the adapter implementation, its options late-bound.
func Impl(opts func() Options) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(adapter.Context, adapter.Connection) (adapter.Session, error) {
		return &Session{o: opts}, nil
	}}
}

// Session answers community.posts calls.
type Session struct{ o func() Options }

func (*Session) Close() error { return nil }

// Call answers one operation.
func (x *Session) Call(ctx adapter.Context, op string, raw json.RawMessage) (json.RawMessage, error) {
	o := x.o()
	if o.Get == nil || o.Text == nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "Hacker News cannot be read here")
	}
	c := client{o: o, ctx: ctx, tenant: ctx.Tenant()}
	var out any
	var err error
	switch op {
	case "search":
		var a community.SearchArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
		}
		out, err = c.search(a)
	case "recent":
		var a community.RecentArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
		}
		out, err = c.recent(a)
	case "thread":
		var a community.ThreadArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments cannot be read: %v", err)
		}
		out, err = c.thread(a)
	default:
		return nil, connectors.Errorf(connectors.CodeNotSupported, "Hacker News has no operation %s", op)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

type client struct {
	o      Options
	ctx    context.Context
	tenant uint64
}

func (c client) get(path string, q url.Values, into any) error {
	u := c.o.base() + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	b, e := c.o.Get(c.ctx, c.tenant, u)
	if e != nil {
		return e
	}
	if err := json.Unmarshal(b, into); err != nil {
		return connectors.Errorf(connectors.CodeUnavailable, "Hacker News's answer cannot be read: %v", err)
	}
	return nil
}

// hit is one HN Search hit.
type hit struct {
	ObjectID    string   `json:"objectID"`
	CreatedAtI  int64    `json:"created_at_i"`
	Author      string   `json:"author"`
	Title       *string  `json:"title"`
	URL         *string  `json:"url"`
	Points      *int     `json:"points"`
	StoryText   *string  `json:"story_text"`
	CommentText *string  `json:"comment_text"`
	NumComments *int     `json:"num_comments"`
	ParentID    *int64   `json:"parent_id"`
	StoryID     *int64   `json:"story_id"`
	StoryTitle  *string  `json:"story_title"`
	Tags        []string `json:"_tags"`
}

type page struct {
	Hits    []hit `json:"hits"`
	NbHits  int   `json:"nbHits"`
	NbPages int   `json:"nbPages"`
	Page    int   `json:"page"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func num[T int | int64](p *T) T {
	if p == nil {
		return 0
	}
	return *p
}

func has(tags []string, t string) bool {
	for _, x := range tags {
		if x == t {
			return true
		}
	}
	return false
}

// kindOf is a hit's or an item's kind.
func kindOf(typ, title string, tags []string) string {
	switch {
	case typ == "comment" || has(tags, "comment"):
		return community.KindComment
	case typ == "job" || has(tags, "job"):
		return community.KindJob
	}
	if k := community.TitleKind(title); k != "" {
		return k
	}
	switch {
	case has(tags, "show_hn"):
		return community.KindShow
	case has(tags, "ask_hn"):
		return community.KindAsk
	}
	return community.KindStory
}

// tagsFor are HN Search tags for kinds: an or of the tags that hold them
// (launch is a story by its title, filtered after).
func tagsFor(kinds []string) string {
	seen := map[string]bool{}
	var parts []string
	for _, k := range kinds {
		t := map[string]string{community.KindStory: "story", community.KindLaunch: "story", community.KindShow: "show_hn", community.KindAsk: "ask_hn", community.KindJob: "job", community.KindComment: "comment"}[k]
		if !seen[t] {
			seen[t] = true
			parts = append(parts, t)
		}
	}
	sort.Strings(parts)
	return "(" + strings.Join(parts, ",") + ")"
}

func defaultKinds(kinds []string) []string {
	if len(kinds) > 0 {
		return kinds
	}
	return []string{community.KindStory, community.KindShow, community.KindAsk, community.KindLaunch, community.KindJob}
}

func onlyLaunch(kinds []string) bool {
	for _, k := range kinds {
		if k != community.KindLaunch {
			return false
		}
	}
	return len(kinds) > 0
}

// posts turns hits into posts of the kinds asked, reading their texts.
func (c client) posts(hits []hit, kinds []string) ([]community.Post, error) {
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	var htmls []string
	var out []community.Post
	for _, h := range hits {
		title := str(h.Title)
		if title == "" {
			title = str(h.StoryTitle)
		}
		k := kindOf("", title, h.Tags)
		if !want[k] {
			continue
		}
		p := community.Post{ID: h.ObjectID, Site: SiteName, Kind: k, URL: ItemURL + h.ObjectID, Link: str(h.URL), Title: title, Author: h.Author,
			PostedAt: community.Stamp(time.Unix(h.CreatedAtI, 0)), Points: num(h.Points), Replies: num(h.NumComments)}
		if k == community.KindComment {
			p.Parent, p.Story, p.Points = idText(num(h.ParentID)), idText(num(h.StoryID)), 0
		}
		htmls = append(htmls, str(h.StoryText)+str(h.CommentText))
		out = append(out, p)
	}
	if err := c.texts(out, htmls); err != nil {
		return nil, err
	}
	return out, nil
}

func idText(n int64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

// texts fills posts' text (and a reply's link) from their HTML, in the
// reader, at most read.MaxFragments at a time.
func (c client) texts(posts []community.Post, htmls []string) error {
	for start := 0; start < len(htmls); start += read.MaxFragments {
		end := min(start+read.MaxFragments, len(htmls))
		any := false
		for _, h := range htmls[start:end] {
			any = any || h != ""
		}
		if !any {
			continue
		}
		fr, err := c.o.Text(c.ctx, htmls[start:end])
		if err != nil || len(fr) != end-start {
			return connectors.Errorf(connectors.CodeUnavailable, "Hacker News's text could not be read: %v", err)
		}
		for i, f := range fr {
			p := &posts[start+i]
			p.Text = f.Text
			if p.Link == "" {
				for _, l := range f.Links {
					if u, err := url.Parse(l); err == nil && !strings.HasSuffix(u.Hostname(), "ycombinator.com") {
						p.Link = l
						break
					}
				}
			}
		}
	}
	return nil
}

func (c client) search(a community.SearchArgs) (community.SearchResult, error) {
	if err := community.CheckKinds(a.Kinds); err != nil {
		return community.SearchResult{}, err
	}
	since, err := community.Time("since", a.Since)
	if err != nil {
		return community.SearchResult{}, err
	}
	until, err := community.Time("until", a.Until)
	if err != nil {
		return community.SearchResult{}, err
	}
	pg := 0
	if a.Cursor != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(a.Cursor, "p"))
		if err != nil || !strings.HasPrefix(a.Cursor, "p") || n < 0 {
			return community.SearchResult{}, connectors.Errorf(connectors.CodeInvalid, "%q is not a cursor search gave", a.Cursor)
		}
		pg = n
	}
	kinds := defaultKinds(a.Kinds)
	q := url.Values{"tags": {tagsFor(kinds)}, "hitsPerPage": {strconv.Itoa(community.Limit(a.Limit))}, "page": {strconv.Itoa(pg)}}
	if a.Author != "" {
		q.Set("tags", q.Get("tags")+",author_"+a.Author)
	}
	query := strings.TrimSpace(a.Query)
	if onlyLaunch(kinds) {
		query = strings.TrimSpace("Launch HN " + query)
	}
	if query != "" {
		q.Set("query", query)
	}
	var nf []string
	if !since.IsZero() {
		nf = append(nf, fmt.Sprintf("created_at_i>=%d", since.Unix()))
	}
	if !until.IsZero() {
		nf = append(nf, fmt.Sprintf("created_at_i<%d", until.Unix()))
	}
	if len(nf) > 0 {
		q.Set("numericFilters", strings.Join(nf, ","))
	}
	var p page
	if err := c.get("/search_by_date", q, &p); err != nil {
		return community.SearchResult{}, err
	}
	posts, err := c.posts(p.Hits, kinds)
	if err != nil {
		return community.SearchResult{}, err
	}
	r := community.SearchResult{Posts: nonNil(posts)}
	if pg+1 < p.NbPages {
		r.Cursor = fmt.Sprintf("p%d", pg+1)
	}
	return r, nil
}

func nonNil(p []community.Post) []community.Post {
	if p == nil {
		return []community.Post{}
	}
	return p
}

// recentWindow is the most hits HN Search pages through; past it recent
// narrows the time window so the oldest posts stay reachable.
const recentWindow = 900

func (c client) recent(a community.RecentArgs) (community.RecentResult, error) {
	if len(a.Kinds) == 0 {
		return community.RecentResult{}, connectors.Errorf(connectors.CodeInvalid, "recent needs the kinds of post to read")
	}
	if err := community.CheckKinds(a.Kinds); err != nil {
		return community.RecentResult{}, err
	}
	now := c.o.now()
	if a.Cursor == "" && a.Since == "" {
		a.Since = community.Stamp(now.Add(-24 * time.Hour))
	}
	cur, err := community.ParseCursor(a.Cursor, a.Since)
	if err != nil {
		return community.RecentResult{}, err
	}
	limit := community.Limit(a.Limit)
	// The cursor's second is read whole (a page never ends inside a
	// second when it can help it), so the next read starts after it.
	from, upper := cur.At.Unix(), int64(0)
	ask := func(pg int) (page, error) {
		nf := fmt.Sprintf("created_at_i>%d", from)
		if upper != 0 {
			nf += fmt.Sprintf(",created_at_i<=%d", upper)
		}
		q := url.Values{"tags": {tagsFor(a.Kinds)}, "numericFilters": {nf}, "hitsPerPage": {strconv.Itoa(limit)}, "page": {strconv.Itoa(pg)}}
		if onlyLaunch(a.Kinds) {
			q.Set("query", "Launch HN")
		}
		var p page
		return p, c.get("/search_by_date", q, &p)
	}
	p, err := ask(0)
	if err != nil {
		return community.RecentResult{}, err
	}
	for i := 0; i < 12 && p.NbHits > recentWindow; i++ {
		top := upper
		if top == 0 {
			top = now.Unix()
		}
		if top-from < 2 {
			break
		}
		upper = from + (top-from)/2
		if p, err = ask(0); err != nil {
			return community.RecentResult{}, err
		}
	}
	several := p.NbPages > 1
	if several {
		if p, err = ask(p.NbPages - 1); err != nil {
			return community.RecentResult{}, err
		}
	}
	// the oldest page, oldest first
	hits := append([]hit(nil), p.Hits...)
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].CreatedAtI != hits[j].CreatedAtI {
			return hits[i].CreatedAtI < hits[j].CreatedAtI
		}
		a, _ := strconv.ParseInt(hits[i].ObjectID, 10, 64)
		b, _ := strconv.ParseInt(hits[j].ObjectID, 10, 64)
		return a < b
	})
	if several && len(hits) > 0 {
		// newer pages may hold more of the page's newest second: leave it for next time
		top, n := hits[len(hits)-1].CreatedAtI, len(hits)
		for n > 0 && hits[n-1].CreatedAtI == top {
			n--
		}
		if n > 0 {
			hits = hits[:n]
		}
	}
	next := cur
	switch {
	case !several && upper != 0:
		next = community.Cursor{At: time.Unix(upper, 0).UTC()}
	case len(hits) > 0:
		last := hits[len(hits)-1]
		id, _ := strconv.ParseInt(last.ObjectID, 10, 64)
		next = community.Cursor{At: time.Unix(last.CreatedAtI, 0).UTC(), ID: id}
	}
	posts, err := c.posts(hits, a.Kinds)
	if err != nil {
		return community.RecentResult{}, err
	}
	return community.RecentResult{Posts: nonNil(posts), Cursor: next.String(), More: several || upper != 0}, nil
}

// item is one HN Search item with its children.
type item struct {
	ID         int64   `json:"id"`
	CreatedAtI int64   `json:"created_at_i"`
	Type       string  `json:"type"`
	Author     *string `json:"author"`
	Title      *string `json:"title"`
	URL        *string `json:"url"`
	Text       *string `json:"text"`
	Points     *int    `json:"points"`
	ParentID   *int64  `json:"parent_id"`
	StoryID    *int64  `json:"story_id"`
	Children   []item  `json:"children"`
}

func (c client) thread(a community.ThreadArgs) (community.ThreadResult, error) {
	if _, err := strconv.ParseInt(a.ID, 10, 64); err != nil {
		return community.ThreadResult{}, connectors.Errorf(connectors.CodeNotFound, "there is no Hacker News post %q", a.ID)
	}
	var root item
	if err := c.get("/items/"+a.ID, nil, &root); err != nil {
		return community.ThreadResult{}, err
	}
	if root.ID == 0 {
		return community.ThreadResult{}, connectors.Errorf(connectors.CodeNotFound, "there is no Hacker News post %s", a.ID)
	}
	title := str(root.Title)
	mk := func(it item) community.Post {
		t := str(it.Title)
		if t == "" {
			t = title
		}
		p := community.Post{ID: idText(it.ID), Site: SiteName, Kind: kindOf(it.Type, t, nil), URL: ItemURL + idText(it.ID), Link: str(it.URL), Title: t,
			Author: str(it.Author), PostedAt: community.Stamp(time.Unix(it.CreatedAtI, 0)), Points: num(it.Points), Replies: len(it.Children)}
		if it.Type == "comment" {
			p.Parent, p.Story = idText(num(it.ParentID)), idText(num(it.StoryID))
		}
		return p
	}
	posts := []community.Post{mk(root)}
	htmls := []string{str(root.Text)}
	var walk func(it item, depth int)
	walk = func(it item, depth int) {
		for _, ch := range it.Children {
			if len(posts) > community.MaxReplies {
				return
			}
			if ch.Author == nil && ch.Text == nil { // deleted
				continue
			}
			posts = append(posts, mk(ch))
			htmls = append(htmls, str(ch.Text))
			if depth > 1 {
				walk(ch, depth-1)
			}
		}
	}
	walk(root, community.Depth(a.Depth))
	if err := c.texts(posts, htmls); err != nil {
		return community.ThreadResult{}, err
	}
	return community.ThreadResult{Post: posts[0], Replies: posts[1:]}, nil
}
