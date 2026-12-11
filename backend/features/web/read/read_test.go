package read

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if ChildRequested() {
		ServeChild()
		return
	}
	os.Exit(m.Run())
}

const pressHTML = `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8">
<title>Northwind raises a $40M Series C | Northwind</title>
<meta name="description" content="Funding for a second factory">
<meta property="og:title" content="Northwind raises a $40M Series C">
<meta property="article:published_time" content="2026-10-02T09:00:00Z">
<link rel="alternate" type="application/rss+xml" title="News" href="/feed.xml">
<script type="application/ld+json">{"@context":"https://schema.org","@graph":[{"@type":"Organization","name":"Northwind"},{"@type":"BreadcrumbList"}]}</script>
<style>.x{}</style></head><body>
<header><nav><a href="/about">About</a></nav></header>
<div class="cookie-consent">Accept cookies</div>
<main><article><h1>Northwind raises a $40M Series C</h1>
<p>The round, led by <a href="https://lakeshore.example/">Lakeshore Ventures</a>, funds a <strong>second factory</strong>.</p>
<ul><li>Factory in Duluth</li><li>Office in Rotterdam</li></ul>
<table><tr><th>Round</th><th>Amount</th></tr><tr><td>C</td><td>$40M</td></tr></table>
<p style="display:none">hidden text</p>
<script>alert(1)</script></article></main>
<footer><a href="/privacy">Privacy</a></footer></body></html>`

func TestHTML(t *testing.T) {
	p, err := HTML([]byte(pressHTML), "https://northwind.example/newsroom/series-c", "text/html; charset=utf-8")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Northwind raises a $40M Series C | Northwind" || p.Description != "Funding for a second factory" || p.Lang != "en" {
		t.Fatalf("head %q %q %q", p.Title, p.Description, p.Lang)
	}
	if p.Published != "2026-10-02T09:00:00Z" {
		t.Fatalf("published %q", p.Published)
	}
	for _, want := range []string{"# Northwind raises a $40M Series C", "[Lakeshore Ventures](https://lakeshore.example/)", "**second factory**", "- Factory in Duluth", "| Round | Amount |"} {
		if !strings.Contains(p.Markdown, want) {
			t.Errorf("markdown lacks %q:\n%s", want, p.Markdown)
		}
	}
	for _, bad := range []string{"Accept cookies", "hidden text", "alert(1)", "Privacy"} {
		if strings.Contains(p.Markdown, bad) || strings.Contains(p.Text, bad) {
			t.Errorf("main content holds %q", bad)
		}
	}
	if len(p.Feeds) != 1 || p.Feeds[0].URL != "https://northwind.example/feed.xml" {
		t.Fatalf("feeds %+v", p.Feeds)
	}
	areas := map[string]string{}
	for _, l := range p.Links {
		areas[l.URL] = l.Area
	}
	if areas["https://northwind.example/about"] != "header" || areas["https://northwind.example/privacy"] != "footer" || areas["https://lakeshore.example/"] != "main" {
		t.Fatalf("link areas %v", areas)
	}
	if len(p.Meta.JSONLD) != 1 {
		t.Fatalf("json-ld %v", p.Meta.JSONLD)
	}
	if p.Meta.OG["og:title"] != "Northwind raises a $40M Series C" {
		t.Fatalf("og %v", p.Meta.OG)
	}
}

func TestHTMLCharset(t *testing.T) {
	latin1 := []byte("<html><head><title>Caf\xe9</title></head><body><p>Caf\xe9 cr\xe8me</p></body></html>")
	p, err := HTML(latin1, "https://x.example/", "text/html; charset=iso-8859-1")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Café" || !strings.Contains(p.Text, "Café crème") {
		t.Fatalf("%q %q", p.Title, p.Text)
	}
}

func TestFeeds(t *testing.T) {
	rss := `<?xml version="1.0"?><rss version="2.0"><channel><title>News</title><link>https://n.example/</link>
<item><title>Launch</title><link>https://n.example/a</link><pubDate>Fri, 20 Nov 2026 09:00:00 +0000</pubDate><description>&lt;p&gt;The &lt;b&gt;X2&lt;/b&gt;&lt;/p&gt;</description></item></channel></rss>`
	f, err := ParseFeed([]byte(rss), "https://n.example/feed.xml")
	if err != nil || f.Title != "News" || len(f.Entries) != 1 {
		t.Fatalf("%+v %v", f, err)
	}
	if e := f.Entries[0]; e.Date != "2026-11-20T09:00:00Z" || e.Link != "https://n.example/a" || strings.Contains(e.Summary, "<") {
		t.Fatalf("entry %+v", e)
	}
	atom := `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>Blog</title><link href="https://n.example/blog"/>
<entry><title>Post</title><link rel="alternate" href="/blog/post"/><updated>2026-11-01T10:00:00Z</updated><summary>Hi</summary></entry></feed>`
	f, err = ParseFeed([]byte(atom), "https://n.example/atom.xml")
	if err != nil || len(f.Entries) != 1 || f.Entries[0].Link != "https://n.example/blog/post" {
		t.Fatalf("%+v %v", f, err)
	}
	sm := `<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://n.example/about</loc><lastmod>2026-01-02</lastmod></url></urlset>`
	s, err := ParseSitemap([]byte(sm), "https://n.example/sitemap.xml")
	if err != nil || len(s.URLs) != 1 || s.URLs[0].Loc != "https://n.example/about" {
		t.Fatalf("%+v %v", s, err)
	}
	idx := `<?xml version="1.0"?><sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><sitemap><loc>https://n.example/news-sitemap.xml</loc></sitemap></sitemapindex>`
	s, err = ParseSitemap([]byte(idx), "https://n.example/sitemap.xml")
	if err != nil || len(s.Sitemaps) != 1 {
		t.Fatalf("%+v %v", s, err)
	}
}

// A page is read in a child of this program, which answers for it.
func TestChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := Child(exe)(context.Background(), Input{Kind: KindHTML, URL: "https://northwind.example/newsroom/series-c", ContentType: "text/html", Body: []byte(pressHTML)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Page == nil || !strings.Contains(out.Page.Markdown, "Lakeshore Ventures") {
		t.Fatalf("%+v", out)
	}
	out, err = Child(exe)(context.Background(), Input{Kind: KindFeed, URL: "https://n.example/feed.xml", Body: []byte("not a feed")})
	if err == nil {
		t.Fatalf("a broken feed read as %+v", out)
	}
}

// A child that crashes or never answers fails the read, and the parent
// carries on.
func TestChildFails(t *testing.T) {
	dir := t.TempDir()
	script := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	in := Input{Kind: KindHTML, URL: "https://x.example/", Body: []byte("<p>x</p>")}
	if _, err := Child(script("crash", "exit 3"))(context.Background(), in); err == nil || !strings.Contains(err.Error(), "safely") {
		t.Fatalf("crash: %v", err)
	}
	old := childWait
	childWait = 300 * time.Millisecond
	t.Cleanup(func() { childWait = old })
	start := time.Now()
	if _, err := Child(script("hang", "exec sleep 30"))(context.Background(), in); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("hang: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("the hanging child was waited for %s", time.Since(start))
	}
	if _, err := Child("/nonexistent")(context.Background(), Input{Kind: KindHTML, Body: make([]byte, MaxInput+1)}); err == nil {
		t.Fatal("an oversized document was sent to a child")
	}
}

// Fragments read HN-style snippets as text with their links, dropping
// scripts and resolving relative links.
func TestFragments(t *testing.T) {
	out, err := Read(Input{Kind: KindFragments, URL: "https://news.ycombinator.com/item?id=1", Body: []byte(`["Acme | Remote | <a href=\"https:&#x2F;&#x2F;acme.example&#x2F;jobs\" rel=\"nofollow\">https:&#x2F;&#x2F;acme.example&#x2F;jo...</a><p>We are hiring a Go engineer &amp; a designer.<script>alert(1)</script>", "<i>plain</i> <a href=\"/user?id=pg\">pg</a>"]`)})
	if err != nil {
		t.Fatal(err)
	}
	f := out.Fragments
	if len(f) != 2 || f[0].Text != "Acme | Remote | https://acme.example/jo...\nWe are hiring a Go engineer & a designer." || len(f[0].Links) != 1 || f[0].Links[0] != "https://acme.example/jobs" {
		t.Fatalf("%+v", f)
	}
	if f[1].Text != "plain pg" || f[1].Links[0] != "https://news.ycombinator.com/user?id=pg" {
		t.Fatalf("%+v", f[1])
	}
	if _, err := Read(Input{Kind: KindFragments, Body: []byte(`{}`)}); err == nil {
		t.Fatal("an object read as fragments")
	}
}
