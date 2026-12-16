package landinghtml

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

var update = flag.Bool("update", false, "write the golden files again")

const formBase = "https://axiom.test/f/"

// joins are the open invites' join links the join fixtures name.
var joins = map[string]string{"beta": "https://chat.axiom.test/join/i1_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg"}

// assets are the uploaded images' addresses the assets fixture names (forge 62f-5).
var assets = map[string]string{"a1": "https://axiom.test/p/1/launch/i/a1", "a2": "https://axiom.test/p/1/launch/i/a2"}

// TestGolden renders each testdata/<name>.json and compares the HTML, the
// text and the problems with <name>.html, <name>.txt and
// <name>.problems.json (go test ./features/text/landinghtml -update after
// a deliberate change).
func TestGolden(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.json")
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, ".problems.json") {
			continue
		}
		n++
		name := strings.TrimSuffix(f, ".json")
		t.Run(filepath.Base(name), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var p Page
			if err := json.Unmarshal(raw, &p); err != nil {
				t.Fatal(err)
			}
			res := Render(p, Options{FormBase: formBase, Canonical: "https://axiom.test/p/1/launch", Joins: joins, Assets: assets})
			probs, _ := json.MarshalIndent(res.Problems, "", "  ")
			golden(t, name+".html", []byte(res.HTML))
			golden(t, name+".txt", []byte(res.Text+"\n"))
			golden(t, name+".problems.json", append(probs, '\n'))
			wellFormed(t, res.HTML)
			if got := strings.Count(res.HTML, "<a "); got != res.Links {
				t.Errorf("links %d, but %d <a> elements", res.Links, got)
			}
		})
	}
	if n < 3 {
		t.Fatalf("only %d fixtures", n)
	}
}

func golden(t *testing.T, path string, got []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("%s differs from what Render draws now (run with -update after a deliberate change)", path)
	}
}

// wellFormed parses the HTML and refuses scripts, event handlers, style
// attributes and addresses that are not http(s), mailto or an anchor; the
// only frames are forms' links.
func wellFormed(t *testing.T, s string) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "script" || n.Data == "object" || n.Data == "embed" {
				t.Errorf("element %s", n.Data)
			}
			for _, a := range n.Attr {
				if strings.HasPrefix(a.Key, "on") || a.Key == "style" {
					t.Errorf("attribute %s on %s", a.Key, n.Data)
				}
				if a.Key == "href" || a.Key == "src" {
					if n.Data == "iframe" {
						if !strings.HasPrefix(a.Val, formBase) {
							t.Errorf("frame %q", a.Val)
						}
					} else if !safe(a.Val, a.Key == "href") && !strings.HasPrefix(a.Val, "#") {
						t.Errorf("%s=%q", a.Key, a.Val)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
}

func TestScriptOnlyWhenAsked(t *testing.T) {
	p := Page{Title: "x", Sections: []Section{{Type: Text, Text: "hi"}}}
	if strings.Contains(Render(p, Options{}).HTML, "<script") {
		t.Error("a script without Options.Script")
	}
	h := Render(p, Options{Script: "https://axiom.test/gtm.js?k=abc", Nonce: "abcdefgh12"}).HTML
	if !strings.Contains(h, `<script async src="https://axiom.test/gtm.js?k=abc" nonce="abcdefgh12"></script>`) {
		t.Errorf("no script:\n%s", h)
	}
	if strings.Contains(Render(p, Options{Script: "javascript:x"}).HTML, "<script") {
		t.Error("a script from an unsafe address")
	}
}

func TestFormsOnlyFromTheWorkspace(t *testing.T) {
	for u, ok := range map[string]bool{
		formBase + "1_abc": true, "https://evil.test/f/1_abc": false, formBase: false, formBase + "1_abc/../x": false, formBase + "x?y=1": false,
	} {
		res := Render(Page{Title: "x", Sections: []Section{{Type: Form, Title: "Sign up", Href: u}}}, Options{FormBase: formBase})
		if got := strings.Contains(res.HTML, "<iframe"); got != ok {
			t.Errorf("%q framed %v, want %v (%v)", u, got, ok, res.Problems)
		}
		if ok && (len(res.Forms) != 1 || res.Forms[0] != u) {
			t.Errorf("forms %v", res.Forms)
		}
	}
}

func TestSectionLimit(t *testing.T) {
	var ss []Section
	for i := 0; i < MaxSections+3; i++ {
		ss = append(ss, Section{Type: Text, Text: "x"})
	}
	res := Render(Page{Title: "x", Sections: ss}, Options{})
	if strings.Count(res.HTML, `<section class="text`) != MaxSections || len(res.Problems) != 1 {
		t.Errorf("want %d sections and one problem, got %d and %v", MaxSections, strings.Count(res.HTML, `<section class="text`), res.Problems)
	}
}

// Assets lists each uploaded image a page names once, from sections and
// items, leaving addresses and malformed ids out (forge 62f-5).
func TestAssets(t *testing.T) {
	got := Assets([]Section{{Image: "asset:a1"}, {Image: "https://x.test/a.png", Items: []Item{{Image: "asset:a2"}, {Image: "asset:a1"}, {Image: "asset:no good"}}}})
	if strings.Join(got, ",") != "a1,a2" {
		t.Fatalf("assets %v", got)
	}
}
