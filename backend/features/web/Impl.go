package web

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/web/read"
)

// Deps are what web.fetch needs: the fetcher and the reader (the child
// process in a server).
type Deps struct {
	Fetcher *Fetcher
	Reader  read.Reader
}

// Impl is web.fetch's implementation, its deps late-bound.
func Impl(deps func() Deps) adapter.Impl {
	return adapter.Impl{Type: TypeID, Open: func(adapter.Context, adapter.Connection) (adapter.Session, error) {
		return session{deps}, nil
	}}
}

type session struct{ deps func() Deps }

func (session) Close() error { return nil }

// ReadArgs are read's arguments, and feed's.
type ReadArgs struct {
	URL string `json:"url"`
}

// PageResult is read's result.
type PageResult struct {
	URL       string `json:"url"`
	FinalURL  string `json:"finalUrl"`
	Status    int    `json:"status"`
	FetchedAt string `json:"fetchedAt"`
	read.Page
}

// DiscoverArgs are discover's arguments.
type DiscoverArgs struct {
	Site  string `json:"site"`
	Limit int    `json:"limit,omitempty"`
}

// DiscoverResult is discover's result.
type DiscoverResult struct {
	Site        string      `json:"site"`
	Title       string      `json:"title,omitempty"`
	Description string      `json:"description,omitempty"`
	Pages       []SitePage  `json:"pages"`
	Feeds       []read.Link `json:"feeds"`
	Sitemaps    []string    `json:"sitemaps,omitempty"`
}

// FeedResult is feed's result.
type FeedResult struct {
	URL string `json:"url"`
	read.Feed
}

func (s session) Call(ctx adapter.Context, op string, raw json.RawMessage) (json.RawMessage, error) {
	d := s.deps()
	if d.Fetcher == nil || d.Reader == nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "web reading is not available on this server")
	}
	tenant := ctx.Tenant()
	switch op {
	case "check":
		return json.Marshal(map[string]any{"ok": true})
	case "read":
		var a ReadArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments are not read's: %v", err)
		}
		r, e := ReadPage(ctx, d, tenant, a.URL)
		if e != nil {
			return nil, e
		}
		return json.Marshal(r)
	case "feed":
		var a ReadArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments are not feed's: %v", err)
		}
		res, e := d.Fetcher.Fetch(ctx, tenant, a.URL)
		if e != nil {
			return nil, e
		}
		out, err := d.Reader(ctx, read.Input{Kind: read.KindFeed, URL: res.FinalURL, ContentType: res.ContentType, Body: res.Body})
		if err != nil || out.Feed == nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "%s is not a feed that can be read: %v", a.URL, errText(err))
		}
		return json.Marshal(FeedResult{URL: res.FinalURL, Feed: *out.Feed})
	case "discover":
		var a DiscoverArgs
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, connectors.Errorf(connectors.CodeInvalid, "the arguments are not discover's: %v", err)
		}
		r, e := Discover(ctx, d, tenant, a)
		if e != nil {
			return nil, e
		}
		return json.Marshal(r)
	}
	return nil, connectors.Errorf(connectors.CodeNotSupported, "web.fetch has no operation %q", op)
}

func errText(err error) string {
	if err == nil {
		return "it holds nothing readable"
	}
	return err.Error()
}

// ReadPage fetches and reads one page.
func ReadPage(ctx context.Context, d Deps, tenant uint64, raw string) (PageResult, *connectors.Error) {
	res, e := d.Fetcher.Fetch(ctx, tenant, raw)
	if e != nil {
		return PageResult{}, e
	}
	out, err := d.Reader(ctx, read.Input{Kind: read.KindHTML, URL: res.FinalURL, ContentType: res.ContentType, Body: res.Body})
	if err != nil || out.Page == nil {
		return PageResult{}, connectors.Errorf(connectors.CodeInvalid, "%s could not be read: %v", raw, errText(err))
	}
	p := *out.Page
	p.Truncated = p.Truncated || res.Truncated
	return PageResult{URL: res.URL, FinalURL: res.FinalURL, Status: res.Status, FetchedAt: res.FetchedAt, Page: p}, nil
}

// Discover reads a site's home page and sitemaps and sorts their pages.
func Discover(ctx context.Context, d Deps, tenant uint64, a DiscoverArgs) (DiscoverResult, *connectors.Error) {
	limit := a.Limit
	if limit <= 0 {
		limit = 10
	}
	site, e := CheckURL(a.Site, d.Fetcher.Allow)
	if e != nil {
		return DiscoverResult{}, e
	}
	home := &url.URL{Scheme: site.Scheme, Host: site.Host, Path: "/"}
	page, e := ReadPage(ctx, d, tenant, home.String())
	if e != nil {
		return DiscoverResult{}, e
	}
	final, _ := url.Parse(page.FinalURL)
	if final == nil {
		final = home
	}
	r := DiscoverResult{Site: page.FinalURL, Title: page.Title, Description: page.Description, Feeds: page.Feeds}
	type place struct {
		kind string
		at   int
	}
	seen := map[string]bool{strings.TrimSuffix(page.FinalURL, "/"): true}
	placed := map[string]place{}
	byKind := map[string][]SitePage{}
	add := func(p SitePage) {
		key := strings.TrimSuffix(p.URL, "/")
		if seen[key] {
			// a page the home links to keeps the date its sitemap gives
			if at, ok := placed[key]; ok && p.LastMod != "" && byKind[at.kind][at.at].LastMod == "" {
				byKind[at.kind][at.at].LastMod = p.LastMod
			}
			return
		}
		u, err := url.Parse(p.URL)
		if err != nil || !sameSite(final, u) {
			return
		}
		seen[key] = true
		if isFeed(u) {
			r.Feeds = append(r.Feeds, read.Link{URL: p.URL, Text: p.Text})
			return
		}
		p.Kind, p.Item = Classify(u, p.Text)
		if p.Kind == KindOther && p.From == "sitemap" {
			return // a site's other pages are many; only linked ones are kept
		}
		placed[key] = place{p.Kind, len(byKind[p.Kind])}
		byKind[p.Kind] = append(byKind[p.Kind], p)
	}
	for _, l := range page.Links {
		add(SitePage{URL: l.URL, Text: l.Text, From: "home", area: l.Area})
	}
	// sitemaps: those robots.txt names, else /sitemap.xml; an index's
	// children are followed, at most three
	maps := d.Fetcher.robots(ctx, tenant, final).Sitemaps
	if len(maps) == 0 {
		maps = []string{(&url.URL{Scheme: final.Scheme, Host: final.Host, Path: "/sitemap.xml"}).String()}
	}
	followed := 0
	for i := 0; i < len(maps) && followed < 4; i++ {
		res, e := d.Fetcher.Fetch(ctx, tenant, maps[i])
		if e != nil {
			continue
		}
		out, err := d.Reader(ctx, read.Input{Kind: read.KindSitemap, URL: res.FinalURL, ContentType: res.ContentType, Body: res.Body})
		if err != nil || out.Sitemap == nil {
			continue
		}
		followed++
		r.Sitemaps = append(r.Sitemaps, res.FinalURL)
		for _, u := range out.Sitemap.URLs {
			add(SitePage{URL: u.Loc, LastMod: u.LastMod, From: "sitemap"})
		}
		maps = append(maps, preferred(out.Sitemap.Sitemaps, 3)...)
	}
	for _, k := range append(append([]string{}, Kinds...), KindOther) {
		list := byKind[k]
		rank(list)
		if k == KindOther {
			list = list[:min(len(list), limit)]
		} else {
			// a kind's sections, then its newest items
			var sections, items []SitePage
			for _, p := range list {
				if p.Item {
					items = append(items, p)
				} else {
					sections = append(sections, p)
				}
			}
			list = append(sections[:min(len(sections), 3)], items[:min(len(items), limit)]...)
		}
		r.Pages = append(r.Pages, list...)
	}
	if r.Pages == nil {
		r.Pages = []SitePage{}
	}
	if r.Feeds == nil {
		r.Feeds = []read.Link{}
	}
	return r, nil
}

// preferred picks an index's child sitemaps, those naming pages, posts,
// news or press first.
func preferred(maps []string, n int) []string {
	var first, rest []string
	for _, m := range maps {
		l := strings.ToLower(m)
		if strings.Contains(l, "news") || strings.Contains(l, "press") || strings.Contains(l, "post") || strings.Contains(l, "page") {
			first = append(first, m)
		} else {
			rest = append(rest, m)
		}
	}
	all := append(first, rest...)
	return all[:min(len(all), n)]
}

func isFeed(u *url.URL) bool {
	p := strings.ToLower(u.Path)
	return strings.HasSuffix(p, "/feed") || strings.HasSuffix(p, "/feed/") || strings.HasSuffix(p, "/rss") || strings.HasSuffix(p, ".rss") ||
		strings.HasSuffix(p, "/atom.xml") || strings.HasSuffix(p, "/feed.xml") || strings.HasSuffix(p, "/rss.xml") || strings.HasSuffix(p, "/index.xml")
}
