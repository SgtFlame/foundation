package emailhtml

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

// TestGolden renders each testdata/<name>.json and compares the HTML, the
// text and the problems with <name>.html, <name>.txt and
// <name>.problems.json (go test ./features/text/emailhtml -update after a
// deliberate change).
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
			var d Design
			if err := json.Unmarshal(raw, &d); err != nil {
				t.Fatal(err)
			}
			res := Render(d, Options{})
			probs, _ := json.MarshalIndent(res.Problems, "", "  ")
			golden(t, name+".html", []byte(res.HTML))
			golden(t, name+".txt", []byte(res.Text))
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

// wellFormed parses the HTML and refuses scripts, event handlers and
// addresses that are not http(s), mailto or a merge field.
func wellFormed(t *testing.T, s string) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "script" || n.Data == "iframe" || n.Data == "object" {
				t.Errorf("element %s", n.Data)
			}
			for _, a := range n.Attr {
				if strings.HasPrefix(a.Key, "on") {
					t.Errorf("attribute %s on %s", a.Key, n.Data)
				}
				if a.Key == "href" || a.Key == "src" {
					if !safe(a.Val, a.Key == "href") {
						t.Errorf("%s=%q", a.Key, a.Val)
					}
				}
				if a.Key == "style" && strings.Contains(strings.ToLower(a.Val), "url(") {
					t.Errorf("style with url: %q", a.Val)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
}

func TestMergeFieldsKept(t *testing.T) {
	res := Render(Design{Blocks: []Block{
		{Type: Text, Text: "Hi {{firstName}}, see [this]({{link}})."},
		{Type: Button, Label: "Open", Href: "https://x.test/?c={{contact}}"},
	}}, Options{})
	for _, want := range []string{"Hi {{firstName}}", `href="{{link}}"`, `href="https://x.test/?c={{contact}}"`, `href="{{preferences}}"`, "{{postalAddress}}"} {
		if !strings.Contains(res.HTML, want) {
			t.Errorf("HTML lacks %s", want)
		}
	}
	for _, want := range []string{"Hi {{firstName}}, see this ({{link}}).", "Open: https://x.test/?c={{contact}}", "{{postalAddress}}", "{{preferences}}"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text lacks %s:\n%s", want, res.Text)
		}
	}
	if len(res.Problems) != 0 {
		t.Errorf("problems %v", res.Problems)
	}
}

func TestFooterAddedOnce(t *testing.T) {
	res := Render(Design{Blocks: []Block{{Type: Text, Text: "x"}}}, Options{})
	if strings.Count(res.HTML, "{{preferences}}") != 1 {
		t.Errorf("want one unsubscribe link:\n%s", res.HTML)
	}
	res = Render(Design{Blocks: []Block{{Type: Footer, Text: "mine"}, {Type: Text, Text: "x"}}}, Options{})
	if strings.Count(res.HTML, "{{preferences}}") != 1 || !strings.Contains(res.HTML, "mine") {
		t.Errorf("the design's footer should be the only one")
	}
	res = Render(Design{Blocks: []Block{{Type: Text, Text: "x"}}}, Options{NoFooter: true})
	if strings.Contains(res.HTML, "{{preferences}}") {
		t.Errorf("NoFooter still adds a footer")
	}
}

func TestSafe(t *testing.T) {
	for u, want := range map[string]bool{
		"https://a.test/x?y=1": true, "http://a.test": true, "mailto:a@b.test": true, "{{preferences}}": true, "{{ link }}": true,
		"javascript:alert(1)": false, "JAVASCRIPT:x": false, "data:text/html,x": false, "//a.test": false, "https://": false,
		"https://a.test/\"x": false, "mailto:": false, "{{a}}{{b}}": false, "": false, "vbscript:x": false,
	} {
		if got := safe(u, true); got != want {
			t.Errorf("safe(%q) = %v", u, got)
		}
	}
	if safe("mailto:a@b.test", false) {
		t.Error("an image may not be mailto")
	}
}

func TestBlockLimit(t *testing.T) {
	var bs []Block
	for i := 0; i < MaxBlocks+5; i++ {
		bs = append(bs, Block{Type: Divider})
	}
	res := Render(Design{Blocks: bs}, Options{NoFooter: true})
	if strings.Count(res.HTML, "border-top:1px") != MaxBlocks || len(res.Problems) != 1 {
		t.Errorf("want %d dividers and one problem, got %d and %v", MaxBlocks, strings.Count(res.HTML, "border-top:1px"), res.Problems)
	}
}
