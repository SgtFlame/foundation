package text_test

import (
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/text"
)

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"": "",
		"It is **bold** with a [link](https://example.com) [1].": "It is bold with a link.",
		"See [1](https://example.com) and that [2, 3]":           "See 1 and that",
		"# Title\n\nSome *words* and _more_ ~~gone~~":            "Title Some words and more gone",
		"> quoted\n> > twice\n\nanswer":                          "quoted twice answer",
		"- [x] done\n- [ ] open\n* item\n1. first":               "done open item 1. first",
		"***both*** and **bold *inside* it**":                    "both and bold inside it",
		"Run `a_b **c**` now":                                    "Run a_b **c** now",
		"```go\nx := a * b\n```\nafter":                          "x := a * b after",
		"2 * 3 * 4, snake_case_name, 2**3":                       "2 * 3 * 4, snake_case_name, 2**3",
		"an unclosed **bold":                                     "an unclosed bold",
		"an unclosed `code":                                      "an unclosed code",
		"![a cat](x.png) here":                                   "a cat here",
		"[**strong** label](https://e.com/a_(b)) end":            "strong label end",
		"cut [here](https://exam…":                               "cut here",
		"<https://example.com> and a < b":                        "https://example.com and a < b",
		`not \*emphasis\* [x]`:                                   "not *emphasis* [x]",
		"[[Page|the page]] and [[Other]]":                        "the page and Other",
		"a\n\n---\n\nb":                                          "a b",
		"| a | b |\n|---|---|\n| 1 | 2 |":                        "| a | b | | 1 | 2 |",
		"hi ~5 minutes ~ ok":                                     "hi ~5 minutes ~ ok",
	} {
		if got := text.Plain(in, 0); got != want {
			t.Errorf("Plain(%q) = %q, want %q", in, got, want)
		}
	}
	// Stripped first, cut after: no half of a mark is left
	if got := text.Plain("see [the long label](https://example.com/a/b) now", 12); got != "see the long…" {
		t.Errorf("a link at the cut: %q", got)
	}
	if got := text.Plain(strings.Repeat("**a**", 100), 5); got != "aaaaa…" {
		t.Errorf("emphasis at the cut: %q", got)
	}
	if got := text.Plain("héllo", 5); got != "héllo" {
		t.Errorf("text that fits: %q", got)
	}
	if got := text.Plain("abe\u0301d", 3); got != "ab…" {
		t.Errorf("an accent at the cut: %q", got)
	}
	if got := text.Plain("ab👩\u200d💻 x", 3); got != "ab…" {
		t.Errorf("a joined emoji at the cut: %q", got)
	}
}
