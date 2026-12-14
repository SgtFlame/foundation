package gtmprefs

import (
	"strings"
	"testing"
)

// A tracking token names one row and one address: an edited address, row
// or tenant, or a javascript: address, is refused, so the redirector is
// never an open redirect.
func TestTrackToken(t *testing.T) {
	k := []byte("0123456789abcdef0123456789abcdef")
	u := "https://example.com/pricing?a=1&b=2#top"
	tok, err := TrackToken(k, 7, "124-125", u)
	if err != nil {
		t.Fatal(err)
	}
	if tn, row, got, err := ParseTrack(k, tok); err != nil || tn != 7 || row != "124-125" || got != u {
		t.Fatalf("parse: %d %q %q %v", tn, row, got, err)
	}
	open, _ := TrackToken(k, 7, "124-125", "")
	if _, _, got, err := ParseTrack(k, open); err != nil || got != "" {
		t.Fatalf("open: %q %v", got, err)
	}
	other, _ := TrackToken(k, 7, "124-126", "https://evil.example/")
	p, q := strings.Split(tok, "."), strings.Split(other, ".")
	for name, c := range map[string]struct {
		tok  string
		want error
	}{
		"another address": {strings.Join([]string{p[0], p[1], q[2], p[3]}, "."), ErrForged},
		"another row":     {strings.Join([]string{p[0], q[1], p[2], p[3]}, "."), ErrForged},
		"another tenant":  {"t8." + strings.Join(p[1:], "."), ErrForged},
		"open for click":  {strings.Join([]string{p[0], p[1], "o", p[3]}, "."), ErrForged},
		"bad row":         {strings.Join([]string{p[0], "a.b", p[2], p[3]}, "."), ErrMalformed},
		"not ours":        {"p7_abc", ErrMalformed},
		"empty":           {"", ErrMalformed},
	} {
		if _, _, _, err := ParseTrack(k, c.tok); err != c.want {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := TrackToken(k, 7, "124-125", "javascript:alert(1)"); err == nil {
		t.Errorf("a javascript: address was tracked")
	}
}

// Track replaces http(s) links by merge fields, leaves merge-field links and
// mailto alone, and gives each row its own signed links.
func TestTrack(t *testing.T) {
	k := []byte("0123456789abcdef0123456789abcdef")
	body := `<html><body><a href="https://example.com/a?x=1&amp;y=2">A</a> <a class="b" href='http://example.com/b'>B</a> <a href="{{preferences}}">Prefs</a> <a href="mailto:hi@example.com">Mail</a></body></html>`
	out, merge, err := Track(k, "https://axiom.example/", 7, body, []string{"1-2", "1-3"}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<a href="{{track1}}">A</a>`, `<a class="b" href="{{track2}}">B</a>`, `href="{{preferences}}"`, `href="mailto:hi@example.com"`, `<img src="{{trackOpen}}"`} {
		if !strings.Contains(out, want) {
			t.Errorf("body lacks %s: %s", want, out)
		}
	}
	if strings.Contains(out, "{{track3}}") {
		t.Errorf("more than two links tracked: %s", out)
	}
	if len(merge) != 2 || merge["1-2"]["track1"] == merge["1-3"]["track1"] {
		t.Fatalf("merge: %v", merge)
	}
	link := merge["1-2"]["track1"]
	if !strings.HasPrefix(link, "https://axiom.example/t/t7.1-2.") {
		t.Fatalf("link: %s", link)
	}
	_, row, u, err := ParseTrack(k, strings.TrimPrefix(link, "https://axiom.example/t/"))
	if err != nil || row != "1-2" || u != "https://example.com/a?x=1&y=2" {
		t.Errorf("link parses to %q %q %v", row, u, err)
	}
	if merge["1-3"]["trackOpen"] == "" {
		t.Errorf("no open image link")
	}
	plain, m2, _ := Track(k, "https://axiom.example", 7, "<p>No links</p>", []string{"1-2"}, true, false)
	if plain != "<p>No links</p>" || len(m2["1-2"]) != 0 {
		t.Errorf("no links: %q %v", plain, m2)
	}
	off, m3, _ := Track(k, "https://axiom.example", 7, body, []string{"1-2"}, false, true)
	if strings.Contains(off, "{{track1}}") || !strings.Contains(off, "{{trackOpen}}") || len(m3["1-2"]) != 1 {
		t.Errorf("links off: %q %v", off, m3)
	}
}
