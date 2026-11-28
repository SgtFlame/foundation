package prosemirror

import (
	"strings"
	"testing"
)

// FromMarkdown reads what Markdown writes back the same (forge 35a-3).
func TestFromMarkdownRoundTrip(t *testing.T) {
	md := strings.TrimSpace("# Standard operating procedure\n\n" +
		"## Purpose\n\n" +
		"Why this procedure exists, with **bold**, _italic_, ~~gone~~, `code` and a [link](https://example.com).\n\n" +
		"- First\n- Second\n  - Nested\n\n" +
		"1. One\n2. Two\n\n" +
		"- [ ] Open\n- [x] Done\n\n" +
		"> Quoted text\n\n" +
		"```go\nfunc main() {}\n```\n\n" +
		"---\n\n" +
		"A line\\\nbroken")
	doc := FromMarkdown(md)
	if got := strings.TrimSpace(Markdown(doc)); got != md {
		t.Fatalf("round trip:\n%s\n--- want ---\n%s", got, md)
	}
	if doc.Content[0].Type != "heading" || doc.Content[0].intAttr("level", 0) != 1 {
		t.Fatalf("first block: %+v", doc.Content[0])
	}
}

func TestFromMarkdownEmpty(t *testing.T) {
	if doc := FromMarkdown("  \n"); len(doc.Content) != 1 || doc.Content[0].Type != "paragraph" {
		t.Fatalf("empty: %+v", doc)
	}
}
