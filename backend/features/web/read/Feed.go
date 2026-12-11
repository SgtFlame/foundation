package read

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

// xmlDecoder reads XML in any character set the document declares, never
// expanding entities beyond the standard ones (encoding/xml has no
// external entities or DTD expansion).
func xmlDecoder(raw []byte) *xml.Decoder {
	d := xml.NewDecoder(io.LimitReader(bytes.NewReader(raw), MaxInput))
	d.CharsetReader = charset.NewReaderLabel
	d.Strict = false
	d.Entity = xml.HTMLEntity
	return d
}

type rssDoc struct {
	XMLName xml.Name
	Channel struct {
		Title string    `xml:"title"`
		Link  []xmlLink `xml:"link"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
	// RSS 1.0 (RDF) puts items beside the channel.
	Items []rssItem `xml:"item"`
	// Atom
	Title   string      `xml:"title"`
	Links   []xmlLink   `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

type xmlLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Text string `xml:",chardata"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Date        string `xml:"date"` // dc:date
	Description string `xml:"description"`
}

type atomEntry struct {
	Title     string    `xml:"title"`
	Links     []xmlLink `xml:"link"`
	Published string    `xml:"published"`
	Updated   string    `xml:"updated"`
	Summary   string    `xml:"summary"`
	Content   string    `xml:"content"`
}

// ParseFeed reads an RSS 2.0, RSS 1.0 or Atom feed, newest entries as the
// feed orders them, links made absolute against the feed's URL.
func ParseFeed(raw []byte, feedURL string) (*Feed, error) {
	var d rssDoc
	if err := xmlDecoder(raw).Decode(&d); err != nil {
		return nil, errors.New("the feed is not RSS or Atom XML")
	}
	base, _ := url.Parse(feedURL)
	f := &Feed{}
	switch strings.ToLower(d.XMLName.Local) {
	case "rss", "rdf":
		f.Title = clean(d.Channel.Title)
		for _, l := range d.Channel.Link {
			if u := resolve(base, firstNonEmpty(l.Text, l.Href)); u != "" {
				f.Link = u
				break
			}
		}
		for _, it := range append(d.Channel.Items, d.Items...) {
			link := resolve(base, firstNonEmpty(it.Link, it.GUID))
			if link == "" {
				continue
			}
			f.Entries = append(f.Entries, FeedEntry{Title: clean(it.Title), Link: link, Date: Time(firstNonEmpty(it.PubDate, it.Date)), Summary: cut(stripHTML(it.Description), 1000)})
			if len(f.Entries) >= MaxEntries {
				break
			}
		}
	case "feed":
		f.Title = clean(d.Title)
		f.Link = atomLink(base, d.Links)
		for _, e := range d.Entries {
			link := atomLink(base, e.Links)
			if link == "" {
				continue
			}
			f.Entries = append(f.Entries, FeedEntry{Title: clean(stripHTML(e.Title)), Link: link, Date: Time(firstNonEmpty(e.Published, e.Updated)), Summary: cut(stripHTML(firstNonEmpty(e.Summary, e.Content)), 1000)})
			if len(f.Entries) >= MaxEntries {
				break
			}
		}
	default:
		return nil, errors.New("the feed is not RSS or Atom")
	}
	return f, nil
}

func atomLink(base *url.URL, links []xmlLink) string {
	for _, l := range links {
		if l.Rel == "" || l.Rel == "alternate" {
			if u := resolve(base, l.Href); u != "" {
				return u
			}
		}
	}
	return ""
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x = strings.TrimSpace(x); x != "" {
			return x
		}
	}
	return ""
}

// stripHTML is the text of an HTML fragment (a feed's description).
func stripHTML(s string) string {
	if !strings.Contains(s, "<") && !strings.Contains(s, "&") {
		return clean(s)
	}
	nodes, err := html.ParseFragment(strings.NewReader(s), nil)
	if err != nil {
		return clean(s)
	}
	var b strings.Builder
	for _, n := range nodes {
		b.WriteString(textOf(n))
	}
	return clean(b.String())
}

type sitemapDoc struct {
	XMLName xml.Name
	URLs    []struct {
		Loc     string `xml:"loc"`
		LastMod string `xml:"lastmod"`
	} `xml:"url"`
	Sitemaps []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

// ParseSitemap reads a sitemap or a sitemap index.
func ParseSitemap(raw []byte, mapURL string) (*Sitemap, error) {
	var d sitemapDoc
	if err := xmlDecoder(raw).Decode(&d); err != nil {
		return nil, errors.New("the sitemap is not XML")
	}
	base, _ := url.Parse(mapURL)
	s := &Sitemap{}
	switch strings.ToLower(d.XMLName.Local) {
	case "urlset":
		for _, u := range d.URLs {
			if loc := resolve(base, u.Loc); loc != "" {
				s.URLs = append(s.URLs, SitemapURL{Loc: loc, LastMod: Time(u.LastMod)})
				if len(s.URLs) >= MaxEntries {
					break
				}
			}
		}
	case "sitemapindex":
		for _, m := range d.Sitemaps {
			if loc := resolve(base, m.Loc); loc != "" {
				s.Sitemaps = append(s.Sitemaps, loc)
				if len(s.Sitemaps) >= 50 {
					break
				}
			}
		}
	default:
		return nil, errors.New("the document is not a sitemap")
	}
	return s, nil
}

// Read reads one Input in this process: what the child runs.
func Read(in Input) (Output, error) {
	if len(in.Body) > MaxInput {
		return Output{}, errors.New("the document is too large to read")
	}
	switch in.Kind {
	case KindHTML:
		p, err := HTML(in.Body, in.URL, in.ContentType)
		return Output{Page: p}, err
	case KindFeed:
		f, err := ParseFeed(in.Body, in.URL)
		return Output{Feed: f}, err
	case KindSitemap:
		s, err := ParseSitemap(in.Body, in.URL)
		return Output{Sitemap: s}, err
	case KindFragments:
		f, err := Fragments(in.Body, in.URL)
		return Output{Fragments: f}, err
	}
	return Output{}, errors.New("unknown kind " + string(in.Kind))
}
