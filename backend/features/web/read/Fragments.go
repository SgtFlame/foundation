package read

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Fragments reads a JSON array of HTML snippets (body) as their plain
// text and links, resolving relative links against pageURL. Paragraphs
// and line breaks become new lines; a link's text is kept, its address
// listed in Links; scripts and styles are dropped.
func Fragments(body []byte, pageURL string) ([]Fragment, error) {
	var snippets []string
	if err := json.Unmarshal(body, &snippets); err != nil {
		return nil, errors.New("fragments must be a JSON array of strings")
	}
	if len(snippets) > MaxFragments {
		return nil, errors.New("too many fragments")
	}
	base, _ := url.Parse(pageURL)
	out := make([]Fragment, len(snippets))
	for i, s := range snippets {
		out[i] = fragment(s, base)
	}
	return out, nil
}

func fragment(s string, base *url.URL) Fragment {
	ctx := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(s), ctx)
	if err != nil {
		return Fragment{Text: strings.TrimSpace(s)}
	}
	var b strings.Builder
	var links []string
	seen := map[string]bool{}
	var walkFn func(n *html.Node)
	walkFn = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			b.WriteString(n.Data)
			return
		case html.ElementNode:
			switch n.DataAtom {
			case atom.Script, atom.Style:
				return
			case atom.P, atom.Div, atom.Pre, atom.Li, atom.Blockquote:
				if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
					b.WriteString("\n")
				}
			case atom.Br:
				b.WriteString("\n")
			case atom.A:
				if h := strings.TrimSpace(attr(n, "href")); h != "" {
					if u, err := url.Parse(h); err == nil {
						if base != nil {
							u = base.ResolveReference(u)
						}
						if (u.Scheme == "http" || u.Scheme == "https") && !seen[u.String()] && len(links) < 50 {
							seen[u.String()] = true
							links = append(links, u.String())
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walkFn(c)
		}
	}
	for _, n := range nodes {
		walkFn(n)
	}
	lines := strings.Split(b.String(), "\n")
	keep := lines[:0]
	for _, l := range lines {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			keep = append(keep, l)
		}
	}
	text := strings.Join(keep, "\n")
	if len(text) > MaxText {
		text = text[:MaxText]
	}
	return Fragment{Text: text, Links: links}
}
