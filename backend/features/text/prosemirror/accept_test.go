package prosemirror

import (
	"strings"
	"testing"
)

// A keeper's edit is its suggestions accepted at once: a block it replaced
// goes, the new blocks stay unmarked, and someone else's suggestion stays
// (forge 62m-2a).
func TestAcceptSuggestions(t *testing.T) {
	doc := FromMarkdown("## Where it stands\n\nOld status.\n\n## Other\n\nKeep me.")
	other := SuggestedBy{Author: "2", Name: "Ana", ID: "round-1"}
	doc, err := Suggest(doc, []SuggestEdit{{Find: "Keep me.", Replace: "Keep me!"}}, other)
	if err != nil {
		t.Fatal(err)
	}
	by := SuggestedBy{Author: "agent:9", Name: "Keeper", ID: "keeper-1"}
	doc, err = Suggest(doc, []SuggestEdit{
		{Find: "Old status.", Replace: ""},
		{After: "Where it stands", Blocks: SuggestedBlocks("New status.\n\nSecond line.", by.Edit(1))},
	}, by)
	if err != nil {
		t.Fatal(err)
	}
	got := AcceptSuggestions(doc, SuggestionsBy(by))
	md := Markdown(got)
	if strings.Contains(md, "Old status") || !strings.Contains(md, "New status.") || !strings.Contains(md, "Second line.") {
		t.Errorf("accepted %q", md)
	}
	if len(got.Content) != 5 {
		t.Errorf("blocks %d: %+v", len(got.Content), got.Content)
	}
	// Ana's suggestion is still one
	if !strings.Contains(Markdown(RejectSuggestions(got)), "Keep me.") {
		t.Error("someone else's suggestion was accepted")
	}
	for _, b := range got.Content[:3] {
		for _, c := range b.Content {
			if len(c.Marks) > 0 {
				t.Errorf("left marks on %q: %+v", c.Text, c.Marks)
			}
		}
	}
}
