package prosemirror

import (
	"strings"
	"testing"
)

// Sections run from a heading to the next of its level or higher, their
// text read with suggestions rejected, so a pending suggestion leaves the
// hash as it was (forge 62m-2a).
func TestSections(t *testing.T) {
	doc := FromMarkdown("Intro.\n\n## Where it stands\n\nTwo live.\n\n### Detail\n\n- one\n- two\n\n## Still open\n\nPricing.")
	got := Sections(doc)
	if len(got) != 3 || got[0].Heading != "Where it stands" || got[1].Heading != "Detail" || got[2].Heading != "Still open" {
		t.Fatalf("sections %+v", got)
	}
	if got[0].Text != "Two live.\nDetail\none\ntwo" || got[1].Text != "one\ntwo" || got[2].Text != "Pricing." {
		t.Fatalf("texts %q %q %q", got[0].Text, got[1].Text, got[2].Text)
	}
	if got[0].End != got[2].Index {
		t.Errorf("Where it stands ends at %d, Still open starts at %d", got[0].End, got[2].Index)
	}
	pending, err := Suggest(doc, []SuggestEdit{{Find: "Pricing.", Replace: "Pricing and terms."}}, SuggestedBy{Author: "2", ID: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := FindSection(pending, "Still open"); s.Hash != got[2].Hash {
		t.Errorf("a pending suggestion changed the hash")
	}
	if _, err := FindSection(doc, "Nowhere"); err == nil {
		t.Error("a missing section was found")
	}
}

// A section's body is suggested replaced whole; accepted, it holds only
// the new blocks, whose hash is the new text's (forge 62m-2a).
func TestSuggestSection(t *testing.T) {
	doc := FromMarkdown("## Where it stands\n\nOld status.\n\nMore old.\n\n## Still open\n\nPricing.")
	by := SuggestedBy{Author: "agent:9", Name: "Keeper", ID: "k1"}
	plain := FromMarkdown("New status.").Content
	doc, err := Suggest(doc, []SuggestEdit{{Section: "Where it stands", Blocks: SuggestedBlocks("New status.", by.Edit(0))}}, by)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := FindSection(doc, "Where it stands"); s.Text != "Old status.\nMore old." {
		t.Fatalf("pending section reads %q", s.Text)
	}
	got := AcceptSuggestions(doc, SuggestionsBy(by))
	md := Markdown(got)
	if strings.Contains(md, "old") || strings.Contains(md, "Old") || !strings.Contains(md, "New status.") || !strings.Contains(md, "Pricing.") {
		t.Fatalf("accepted %q", md)
	}
	if s, _ := FindSection(got, "Where it stands"); s.Hash != HashText(SectionText(plain)) {
		t.Errorf("hash %s, written %s", s.Hash, HashText(SectionText(plain)))
	}
	if _, err := Suggest(got, []SuggestEdit{{Section: "Nowhere", Blocks: SuggestedBlocks("x", by)}}, by); err == nil {
		t.Error("a missing section was replaced")
	}
}
