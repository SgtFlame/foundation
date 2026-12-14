package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/web/read"
	"github.com/SgtFlame/foundation/backend/features/web/webtest"
)

func TestMain(m *testing.M) {
	if read.ChildRequested() {
		read.ServeChild()
		return
	}
	os.Exit(m.Run())
}

func TestPublic(t *testing.T) {
	for s, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "127.0.0.1": false, "10.1.2.3": false, "172.16.0.9": false, "192.168.1.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "::1": false, "fe80::1": false, "fc00::1": false,
		"::ffff:127.0.0.1": false, "64:ff9b::a00:1": false, "192.0.2.10": false, "224.0.0.1": false, "255.255.255.255": false,
	} {
		if got := Public(netip.MustParseAddr(s)); got != want {
			t.Errorf("Public(%s) = %v", s, got)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1/", "http://10.0.0.5/admin", "http://169.254.169.254/latest/meta-data/", "http://[::1]/", "http://[::ffff:127.0.0.1]/",
		"http://localhost/", "http://intranet/", "http://db.internal/", "ftp://example.com/", "file:///etc/passwd", "https://user:pw@example.com/",
		"https://example.com:8443/", "gopher://example.com/",
	} {
		if _, e := CheckURL(raw, nil); e == nil {
			t.Errorf("%s was allowed", raw)
		}
	}
	u, e := CheckURL("northwind.example/about#team", nil)
	if e != nil || u.String() != "https://northwind.example/about" {
		t.Fatalf("%v %v", u, e)
	}
	if _, e := CheckURL("http://127.0.0.1:9999/", ParseHosts("127.0.0.1:9999")); e != nil {
		t.Fatalf("an allowed test host was refused: %v", e)
	}
}

// A name resolving to a private address is refused as it is dialled.
func TestDialerRefusesPrivateNames(t *testing.T) {
	d := newDialer(nil)
	if _, err := d.DialContext(context.Background(), "tcp", "localhost:80"); err == nil {
		t.Fatal("localhost was dialled")
	} else if _, ok := err.(refusedDial); !ok {
		t.Fatalf("error %T %v", err, err)
	}
}

func TestRobots(t *testing.T) {
	r := ParseRobots([]byte(`User-agent: Googlebot
Disallow: /

User-agent: *
Disallow: /private/
Disallow: /*.pdf$
Allow: /private/press
Crawl-delay: 2
Sitemap: https://n.example/sitemap.xml
`), UserAgent)
	for p, want := range map[string]bool{"/": true, "/about": true, "/private/x": false, "/private/press/a": true, "/files/a.pdf": false, "/files/a.pdf?x": true, "/robots.txt": true} {
		if got := r.Allows(p); got != want {
			t.Errorf("Allows(%s) = %v", p, got)
		}
	}
	if r.Delay != 2 || len(r.Sitemaps) != 1 {
		t.Fatalf("%+v", r)
	}
	own := ParseRobots([]byte("User-agent: AxiomResearch\nDisallow: /\n\nUser-agent: *\nAllow: /\n"), UserAgent)
	if own.Allows("/about") {
		t.Fatal("a group naming our agent was not used")
	}
}

func testFetcher(t *testing.T) (*webtest.Site, *httptest.Server, Deps) {
	t.Helper()
	site, srv := webtest.Start(t)
	f := NewFetcher(Memory(), ParseHosts(strings.TrimPrefix(srv.URL, "http://")))
	f.Gap = 5 * time.Millisecond
	return site, srv, Deps{Fetcher: f, Reader: read.InProcess}
}

func TestReadPage(t *testing.T) {
	site, srv, d := testFetcher(t)
	ctx := context.Background()
	p, e := ReadPage(ctx, d, 1, srv.URL+"/about")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(p.Title, "About us") || !strings.Contains(p.Text, "Founded in 2014 in Duluth") || strings.Contains(p.Text, "cookies") {
		t.Fatalf("%q %q", p.Title, p.Text)
	}
	// a second read comes from the cache
	if _, e := ReadPage(ctx, d, 1, srv.URL+"/about"); e != nil {
		t.Fatal(e)
	}
	if n := site.Hits("/about"); n != 1 {
		t.Fatalf("/about fetched %d times", n)
	}
	if n := site.Hits("/robots.txt"); n != 1 {
		t.Fatalf("robots.txt fetched %d times", n)
	}
	// another tenant's research has its own cache
	if _, e := ReadPage(ctx, d, 2, srv.URL+"/about"); e != nil || site.Hits("/about") != 2 {
		t.Fatalf("%v, %d", e, site.Hits("/about"))
	}
	moved, e := ReadPage(ctx, d, 1, srv.URL+"/moved")
	if e != nil || !strings.HasSuffix(moved.FinalURL, "/about") || !strings.HasSuffix(moved.URL, "/moved") {
		t.Fatalf("%+v %v", moved.FinalURL, e)
	}
	rel := webtest.Releases[1]
	pr, e := ReadPage(ctx, d, 1, srv.URL+"/newsroom/"+rel.Slug)
	if e != nil || pr.Published != rel.Date+"T09:00:00Z" {
		t.Fatalf("%q %v", pr.Published, e)
	}
}

func TestRefusals(t *testing.T) {
	site, srv, d := testFetcher(t)
	ctx := context.Background()
	cases := map[string]string{
		"/private/prices": connectors.CodeRefused,
		"/to-metadata":    connectors.CodeRefused,
		"/to-loopback":    connectors.CodeRefused,
		"/brochure.pdf":   connectors.CodeRefused,
		"/loop":           connectors.CodeUnavailable,
		"/missing":        connectors.CodeNotFound,
	}
	for path, code := range cases {
		_, e := d.Fetcher.Fetch(ctx, 1, srv.URL+path)
		if e == nil || e.Code != code {
			t.Errorf("%s: %v, want %s", path, e, code)
		}
	}
	if site.Private.Load() != 0 {
		t.Fatal("a path robots.txt forbids was fetched")
	}
	if n := site.Hits("/loop"); n != MaxRedirects+1 {
		t.Fatalf("the loop was followed %d times", n)
	}
}

func TestBigPageIsCut(t *testing.T) {
	_, srv, d := testFetcher(t)
	res, e := d.Fetcher.Fetch(context.Background(), 1, srv.URL+"/big")
	if e != nil {
		t.Fatal(e)
	}
	if !res.Truncated || len(res.Body) != MaxPage {
		t.Fatalf("truncated %v, %d bytes", res.Truncated, len(res.Body))
	}
	p, e := ReadPage(context.Background(), d, 1, srv.URL+"/big")
	if e != nil || !p.Truncated || len(p.Text) > read.MaxText+16 {
		t.Fatalf("%v %v %d", e, p.Truncated, len(p.Text))
	}
}

// A site gets one request at a time, at least the gap apart, whoever asks.
func TestTurns(t *testing.T) {
	var times []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		times = append(times, time.Now())
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<p>" + r.URL.Path + "</p>"))
	}))
	t.Cleanup(srv.Close)
	f := NewFetcher(Memory(), ParseHosts(strings.TrimPrefix(srv.URL, "http://")))
	f.Gap = 150 * time.Millisecond
	done := make(chan struct{})
	for _, p := range []string{"/a", "/b", "/c"} {
		go func() {
			defer func() { done <- struct{}{} }()
			if _, e := f.Fetch(context.Background(), 1, srv.URL+p); e != nil {
				t.Error(e)
			}
		}()
	}
	for range 3 {
		<-done
	}
	if len(times) != 4 { // robots.txt and three pages
		t.Fatalf("%d requests", len(times))
	}
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < 140*time.Millisecond {
			t.Fatalf("requests %d and %d were %s apart", i-1, i, gap)
		}
	}
}

func TestClassify(t *testing.T) {
	for raw, want := range map[string]struct {
		kind string
		item bool
	}{
		"https://n.example/about-us":                    {KindAbout, false},
		"https://n.example/company/news":                {KindNews, false},
		"https://n.example/newsroom/2026-launch":        {KindPress, true},
		"https://n.example/en/products/x2.html":         {KindProducts, true},
		"https://n.example/blog/":                       {KindBlog, false},
		"https://n.example/legal/terms":                 {KindOther, false},
		"https://n.example/press-releases/series-c":     {KindPress, true},
		"https://n.example/customers/case-studies/acme": {KindCustomers, true},
	} {
		u, _ := url.Parse(raw)
		if k, item := Classify(u, ""); k != want.kind || item != want.item {
			t.Errorf("%s: %s %v", raw, k, item)
		}
	}
	u, _ := url.Parse("https://n.example/x")
	if k, _ := Classify(u, "Contact us"); k != KindContact {
		t.Errorf("by text: %s", k)
	}
}

func TestDiscover(t *testing.T) {
	_, srv, d := testFetcher(t)
	r, e := Discover(context.Background(), d, 1, DiscoverArgs{Site: srv.URL, Limit: 2})
	if e != nil {
		t.Fatal(e)
	}
	byKind := map[string][]SitePage{}
	for _, p := range r.Pages {
		byKind[p.Kind] = append(byKind[p.Kind], p)
	}
	for _, k := range []string{KindAbout, KindProducts, KindPress, KindCareers, KindContact} {
		if len(byKind[k]) == 0 {
			t.Errorf("no %s page in %+v", k, r.Pages)
		}
	}
	press := byKind[KindPress]
	if len(press) != 3 || press[0].Item || !strings.HasSuffix(press[0].URL, "/newsroom") ||
		!strings.Contains(press[1].URL, webtest.Releases[0].Slug) || !strings.Contains(press[2].URL, webtest.Releases[1].Slug) {
		t.Fatalf("press %+v", press)
	}
	for _, p := range r.Pages {
		if strings.Contains(p.URL, "/legal/") {
			t.Fatalf("an unlinked other page was kept: %s", p.URL)
		}
	}
	if len(r.Feeds) == 0 || !strings.HasSuffix(r.Feeds[0].URL, "/feed.xml") || len(r.Sitemaps) != 1 {
		t.Fatalf("feeds %+v sitemaps %v", r.Feeds, r.Sitemaps)
	}
	if !strings.Contains(r.Description, "pallets") {
		t.Fatalf("description %q", r.Description)
	}
}

// API takes JSON only, honours robots.txt and never caches (forge 63m-1).
func TestAPI(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /private\n"))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<p>hi</p>"))
		default:
			n++
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte(`{"n":` + strconv.Itoa(n) + `}`))
		}
	}))
	defer srv.Close()
	f := NewFetcher(Memory(), ParseHosts(strings.TrimPrefix(srv.URL, "http://")))
	f.Gap = time.Millisecond
	ctx := context.Background()
	a, e := f.API(ctx, 1, srv.URL+"/v1/items")
	b, e2 := f.API(ctx, 1, srv.URL+"/v1/items")
	if e != nil || e2 != nil || string(a.Body) != `{"n":1}` || string(b.Body) != `{"n":2}` {
		t.Fatalf("%s %s %v %v", a.Body, b.Body, e, e2)
	}
	if _, e := f.API(ctx, 1, srv.URL+"/page"); e == nil || e.Code != connectors.CodeRefused {
		t.Fatalf("html through API: %v", e)
	}
	if _, e := f.API(ctx, 1, srv.URL+"/private/x"); e == nil || e.Code != connectors.CodeRefused {
		t.Fatalf("robots: %v", e)
	}
	if _, e := f.Fetch(ctx, 1, srv.URL+"/v1/items"); e == nil || e.Code != connectors.CodeRefused {
		t.Fatalf("json through Fetch: %v", e)
	}
}
