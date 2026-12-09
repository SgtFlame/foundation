package prosemirror

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Section is a part of a document under a top-level heading (forge
// 62m-2a: what a page keeper owns): the heading's text, its level, the
// index of the heading among the doc's blocks and the end of its body (the
// next heading of its level or higher, else the doc's end), and its body's
// text as it reads with every suggestion rejected, with its hash.
type Section struct {
	Heading string `json:"heading"`
	Level   int    `json:"level"`
	Index   int    `json:"index"`
	End     int    `json:"end"`
	Text    string `json:"text"`
	Hash    string `json:"hash"`
}

// Sections are a document's sections, in order. A heading's text is read
// with every suggestion rejected, so a suggested heading starts none.
func Sections(doc Node) []Section {
	var out []Section
	for i, b := range doc.Content {
		level, ok := headingLevel(b)
		if !ok {
			continue
		}
		heading := strings.TrimSpace(visibleText(b))
		if heading == "" {
			continue
		}
		end := len(doc.Content)
		for j := i + 1; j < len(doc.Content); j++ {
			if l, ok := headingLevel(doc.Content[j]); ok && l <= level && strings.TrimSpace(visibleText(doc.Content[j])) != "" {
				end = j
				break
			}
		}
		text := SectionText(doc.Content[i+1 : end])
		out = append(out, Section{Heading: heading, Level: level, Index: i, End: end, Text: text, Hash: HashText(text)})
	}
	return out
}

// SectionText is blocks' text as it reads with every suggestion rejected:
// each text block's on its own line, inline atoms as an object character.
func SectionText(blocks []Node) string {
	var lines []string
	var walk func(n Node)
	walk = func(n Node) {
		if isTextblock(n) {
			if t := visibleText(n); t != "" { // a suggested block reads as nothing
				lines = append(lines, t)
			}
			return
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	for _, b := range blocks {
		walk(b)
	}
	return strings.Join(lines, "\n")
}

// HashText is the hash a keeper keeps of a section's text.
func HashText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:12])
}

// FindSection is the one section whose heading is heading.
func FindSection(doc Node, heading string) (Section, error) {
	heading = strings.TrimSpace(heading)
	var found []Section
	for _, s := range Sections(doc) {
		if s.Heading == heading {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 0:
		return Section{}, fmt.Errorf("there is no section headed %q", clip(heading))
	case 1:
		return found[0], nil
	}
	return Section{}, fmt.Errorf("%d sections are headed %q", len(found), clip(heading))
}

func headingLevel(n Node) (int, bool) {
	if n.Type != "heading" {
		return 0, false
	}
	switch l := n.Attrs["level"].(type) {
	case float64:
		return int(l), true
	case int:
		return l, true
	}
	return 1, true
}

// suggestSection suggests replacing a section's body by blocks: the
// body's text gets the deletion mark (text already suggested is left as
// it is) and blocks are added at the section's end.
func suggestSection(doc Node, heading string, blocks []Node, by SuggestedBy) (Node, error) {
	if len(blocks) == 0 {
		return Node{}, fmt.Errorf("there are no blocks to add")
	}
	s, err := FindSection(doc, heading)
	if err != nil {
		return Node{}, err
	}
	content := append([]Node(nil), doc.Content[:s.Index+1]...)
	for _, b := range doc.Content[s.Index+1 : s.End] {
		content = append(content, markDeleted(b, by))
	}
	content = append(content, blocks...)
	doc.Content = append(content, doc.Content[s.End:]...)
	return doc, nil
}

func markDeleted(n Node, by SuggestedBy) Node {
	if n.Type == "text" {
		if !hasMark(n.Marks, MarkInsertion) && !hasMark(n.Marks, MarkDeletion) {
			n.Marks = append(append([]Mark(nil), n.Marks...), Mark{Type: MarkDeletion, Attrs: by.attrs(false)})
		}
		return n
	}
	if len(n.Content) > 0 {
		content := make([]Node, len(n.Content))
		for i, c := range n.Content {
			content[i] = markDeleted(c, by)
		}
		n.Content = content
	}
	return n
}

// HasSuggestionsBy tells whether blocks hold a suggestion (an insertion or
// a deletion) by author, such as a page keeper's earlier one still waiting
// for a person (forge 62m-2b).
func HasSuggestionsBy(blocks []Node, author string) bool {
	var walk func(n Node) bool
	walk = func(n Node) bool {
		for _, m := range n.Marks {
			if (m.Type == MarkInsertion || m.Type == MarkDeletion) && m.Attrs["author"] == author {
				return true
			}
		}
		for _, c := range n.Content {
			if walk(c) {
				return true
			}
		}
		return false
	}
	for _, b := range blocks {
		if walk(b) {
			return true
		}
	}
	return false
}
