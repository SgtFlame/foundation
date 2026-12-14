package web

import (
	"net/url"
	"path"
	"sort"
	"strings"
)

// Page kinds discover sorts a site's pages into.
const (
	KindAbout     = "about"
	KindProducts  = "products"
	KindServices  = "services"
	KindPricing   = "pricing"
	KindCustomers = "customers"
	KindPress     = "press"
	KindNews      = "news"
	KindBlog      = "blog"
	KindCareers   = "careers"
	KindContact   = "contact"
	// KindTeam is a page naming a company's people: team, leadership,
	// founders (forge 63m-1, for 63m-3's decision makers).
	KindTeam  = "team"
	KindOther = "other"
)

// Kinds are the page kinds in the order discover lists them.
var Kinds = []string{KindAbout, KindProducts, KindServices, KindPricing, KindCustomers, KindPress, KindNews, KindBlog, KindCareers, KindContact, KindTeam}

// kindWords are the path segments and link words of each kind, tried in
// Kinds' order but press before news (a newsroom is press).
var kindWords = []struct {
	kind  string
	words []string
}{
	{KindPress, []string{"press", "press-releases", "pressreleases", "press-release", "newsroom", "news-room", "media", "media-center", "news-releases", "announcements"}},
	{KindNews, []string{"news", "updates", "in-the-news", "events", "latest"}},
	{KindBlog, []string{"blog", "blogs", "insights", "articles", "stories", "journal", "posts"}},
	{KindAbout, []string{"about", "about-us", "aboutus", "company", "who-we-are", "our-story", "story", "mission", "history"}},
	{KindTeam, []string{"team", "our-team", "the-team", "meet-the-team", "people", "our-people", "leadership", "leadership-team", "management", "founders", "board", "executives"}},
	{KindProducts, []string{"products", "product", "solutions", "solution", "platform", "features", "technology"}},
	{KindServices, []string{"services", "service", "what-we-do", "capabilities", "offerings", "expertise", "industries"}},
	{KindPricing, []string{"pricing", "plans", "prices"}},
	{KindCustomers, []string{"customers", "customer-stories", "case-studies", "case-study", "clients", "testimonials", "success-stories", "portfolio", "work"}},
	{KindCareers, []string{"careers", "career", "jobs", "join-us", "work-with-us", "hiring", "vacancies"}},
	{KindContact, []string{"contact", "contact-us", "contactus", "locations", "offices", "get-in-touch"}},
}

// SitePage is one page discover found.
type SitePage struct {
	URL  string `json:"url"`
	Kind string `json:"kind"`
	// Text is the link's text, when a page linked to it.
	Text string `json:"text,omitempty"`
	// Item is set for a page under its kind's section (one press release
	// rather than the press page).
	Item    bool   `json:"item,omitempty"`
	LastMod string `json:"lastmod,omitempty"`
	// From says where it was found: home, sitemap.
	From string `json:"from"`
	area string
}

// Classify sorts a URL into a kind by its path, then by its link text;
// item says it lies below its kind's section.
func Classify(u *url.URL, text string) (kind string, item bool) {
	segs := segments(u.Path)
	found := -1
	for i, s := range segs {
		for _, kw := range kindWords {
			for _, w := range kw.words {
				if s == w {
					kind, found = kw.kind, i
				}
			}
		}
	}
	if found >= 0 {
		return kind, found < len(segs)-1
	}
	t := strings.ToLower(strings.TrimSpace(text))
	if t != "" && len(t) < 40 {
		t = strings.ReplaceAll(t, " ", "-")
		for _, kw := range kindWords {
			for _, w := range kw.words {
				if t == w || strings.HasPrefix(t, w+"-") || strings.HasSuffix(t, "-"+w) {
					return kw.kind, false
				}
			}
		}
	}
	return KindOther, false
}

func segments(p string) []string {
	var out []string
	for _, s := range strings.Split(strings.ToLower(p), "/") {
		s = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(s, ".html"), ".htm"), ".php")
		if s != "" && s != "index" && s != "en" && s != "en-us" && s != "en-gb" {
			out = append(out, s)
		}
	}
	return out
}

// sameSite tells whether u is on the site (its host, with or without www.).
func sameSite(site, u *url.URL) bool {
	a := strings.TrimPrefix(site.Hostname(), "www.")
	b := strings.TrimPrefix(u.Hostname(), "www.")
	return a == b
}

// rank orders a kind's pages: section pages before items, links from the
// navigation before others, shorter paths first; items newest first.
func rank(pages []SitePage) {
	areaRank := map[string]int{"nav": 0, "header": 0, "footer": 1, "main": 2, "": 3}
	sort.SliceStable(pages, func(i, j int) bool {
		a, b := pages[i], pages[j]
		if a.Item != b.Item {
			return !a.Item
		}
		if a.Item {
			if a.LastMod != b.LastMod {
				return a.LastMod > b.LastMod
			}
		}
		if areaRank[a.area] != areaRank[b.area] {
			return areaRank[a.area] < areaRank[b.area]
		}
		return len(path.Clean(a.URL)) < len(path.Clean(b.URL))
	})
}
