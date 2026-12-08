package prosemirror

import (
	"fmt"
	"strings"
)

// SuggestEdit is one edit a tool suggests (forge 35b-5: docs.suggest):
// Find, text of one block as the document reads with every suggestion
// rejected (no Markdown syntax), suggested replaced by Replace (empty to
// suggest removing it); or Blocks, suggested added after the top-level
// block holding the text After (at the end when After is empty). Find
// and After must each occur exactly once. Blocks with Section suggest
// replacing the body of the section whose top-level heading reads Section
// (forge 62m-2a, a page keeper's write): the body's text suggested
// removed, the blocks added at the section's end.
type SuggestEdit struct {
	Find    string `json:"find,omitempty"`
	Replace string `json:"replace,omitempty"`
	After   string `json:"after,omitempty"`
	Section string `json:"section,omitempty"`
	Blocks  []Node `json:"blocks,omitempty"`
}

// SuggestedBy is whose suggestions they are, as the marks carry it.
type SuggestedBy struct {
	Author string `json:"author"`
	Name   string `json:"name"`
	Time   int64  `json:"time"` // milliseconds since the epoch
	ID     string `json:"id"`
}

// Edit is by for a call's i-th edit: each edit is its own suggestion,
// <id>.<n>, so it is accepted alone, and a call's or a round's are found
// by their id's prefix.
func (b SuggestedBy) Edit(i int) SuggestedBy {
	b.ID = fmt.Sprintf("%s.%d", b.ID, i+1)
	return b
}

// object stands in for an inline atom (a break, a mention) in the text a
// Find is matched against, so a Find never spans one.
const object = "￼"

func (b SuggestedBy) attrs(block bool) map[string]any {
	a := map[string]any{"author": b.Author, "name": b.Name, "time": float64(b.Time), "id": b.ID}
	if block {
		a["block"] = true
	}
	return a
}

// SuggestedBlocks are Markdown's blocks as a suggested addition: every
// text carries the insertion mark with block set, so rejecting it removes
// the blocks whole. Blocks without text are left out, since rejecting
// could not remove them.
func SuggestedBlocks(md string, by SuggestedBy) []Node {
	var out []Node
	for _, n := range FromMarkdown(md).Content {
		if hasText(n) {
			out = append(out, markText(n, Mark{Type: MarkInsertion, Attrs: by.attrs(true)}))
		}
	}
	return out
}

func hasText(n Node) bool {
	if n.Type == "text" {
		return n.Text != ""
	}
	for _, c := range n.Content {
		if hasText(c) {
			return true
		}
	}
	return false
}

// SuggestedNode is one block as a suggested addition, like
// SuggestedBlocks' (forge 62m-1a: a bound block, whose caption is its
// text, so rejecting it removes the block whole).
func SuggestedNode(n Node, by SuggestedBy) Node {
	return markText(n, Mark{Type: MarkInsertion, Attrs: by.attrs(true)})
}

func markText(n Node, m Mark) Node {
	if n.Type == "text" {
		n.Marks = append(withoutMark(withoutMark(n.Marks, MarkInsertion), MarkDeletion), m)
		return n
	}
	if len(n.Content) > 0 {
		content := make([]Node, len(n.Content))
		for i, c := range n.Content {
			content[i] = markText(c, m)
		}
		n.Content = content
	}
	return n
}

// Suggest applies edits to doc as suggestions by, all or none, in order:
// the found text gets the deletion mark and stays, the replacement follows
// it with the insertion mark (keeping the found text's other marks), and
// blocks are added with their insertion marks. The browser's writer does
// the same to a room's document (editors/richtext/suggestApply.ts).
func Suggest(doc Node, edits []SuggestEdit, by SuggestedBy) (Node, error) {
	for i, e := range edits {
		var err error
		if e.Blocks != nil && e.Section != "" {
			doc, err = suggestSection(doc, e.Section, e.Blocks, by.Edit(i))
		} else if e.Blocks != nil {
			doc, err = suggestBlocks(doc, e.After, e.Blocks)
		} else {
			doc, err = suggestReplace(doc, e.Find, e.Replace, by.Edit(i))
		}
		if err != nil {
			return Node{}, fmt.Errorf("edit %d: %w", i+1, err)
		}
	}
	return doc, nil
}

// visibleText is a text block's text as it reads with every suggestion
// rejected, inline atoms as object.
func visibleText(block Node) string {
	var b strings.Builder
	for _, c := range block.Content {
		switch {
		case c.Type != "text":
			b.WriteString(object)
		case !hasMark(c.Marks, MarkInsertion):
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

func isTextblock(n Node) bool {
	if n.Type == "text" || len(n.Content) == 0 {
		return false
	}
	for _, c := range n.Content {
		if !isInline(c) && c.Type != "text" {
			return false
		}
	}
	for _, c := range n.Content {
		if c.Type == "text" {
			return true
		}
	}
	return false
}

// find is the path (child indexes from the doc) of the one text block
// whose visible text holds s once, and where in it, in bytes.
func find(doc Node, s string) ([]int, int, error) {
	if s == "" {
		return nil, 0, fmt.Errorf("there is no text to find")
	}
	if strings.Contains(s, object) {
		return nil, 0, fmt.Errorf("the text to find holds an object")
	}
	var path []int
	at, count := 0, 0
	var walk func(n Node, here []int)
	walk = func(n Node, here []int) {
		if isTextblock(n) {
			t := visibleText(n)
			if k := strings.Count(t, s); k > 0 {
				count += k
				path, at = append([]int(nil), here...), strings.Index(t, s)
			}
			return
		}
		for i, c := range n.Content {
			walk(c, append(here, i))
		}
	}
	walk(doc, nil)
	switch count {
	case 0:
		return nil, 0, fmt.Errorf("the text %q is not in the document (match one block's text exactly, without Markdown)", clip(s))
	case 1:
		return path, at, nil
	}
	return nil, 0, fmt.Errorf("the text %q occurs %d times; include more of the text around it", clip(s), count)
}

func clip(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

// at is a copy of doc with the node at path replaced by f's.
func at(n Node, path []int, f func(Node) Node) Node {
	if len(path) == 0 {
		return f(n)
	}
	content := append([]Node(nil), n.Content...)
	content[path[0]] = at(content[path[0]], path[1:], f)
	n.Content = content
	return n
}

func suggestReplace(doc Node, s, replace string, by SuggestedBy) (Node, error) {
	path, start, err := find(doc, s)
	if err != nil {
		return Node{}, err
	}
	end := start + len(s)
	return at(doc, path, func(block Node) Node {
		var out []Node
		var first *Node
		v := 0 // where the visible text has got to
		for _, c := range block.Content {
			if c.Type != "text" {
				v += len(object)
				out = append(out, c)
				continue
			}
			if hasMark(c.Marks, MarkInsertion) {
				out = append(out, c)
				continue
			}
			a, b := v, v+len(c.Text)
			v = b
			lo, hi := max(a, start), min(b, end)
			if lo >= hi {
				out = append(out, c)
				continue
			}
			if lo > a {
				out = append(out, Node{Type: "text", Text: c.Text[:lo-a], Marks: c.Marks})
			}
			mid := Node{Type: "text", Text: c.Text[lo-a : hi-a], Marks: c.Marks}
			if first == nil {
				f := mid
				first = &f
			}
			if !hasMark(mid.Marks, MarkDeletion) {
				mid.Marks = append(append([]Mark(nil), mid.Marks...), Mark{Type: MarkDeletion, Attrs: by.attrs(false)})
			}
			out = append(out, mid)
			if hi == end && replace != "" {
				marks := append(withoutMark(withoutMark(first.Marks, MarkInsertion), MarkDeletion), Mark{Type: MarkInsertion, Attrs: by.attrs(false)})
				out = append(out, Node{Type: "text", Text: replace, Marks: marks})
			}
			if hi < b {
				out = append(out, Node{Type: "text", Text: c.Text[hi-a:], Marks: c.Marks})
			}
		}
		block.Content = joinText(out)
		return block
	}), nil
}

// joinText joins neighbouring texts with the same marks, as ProseMirror
// keeps them.
func joinText(nodes []Node) []Node {
	var out []Node
	for _, c := range nodes {
		if k := len(out); k > 0 && c.Type == "text" && out[k-1].Type == "text" && sameMarkList(out[k-1].Marks, c.Marks) {
			out[k-1].Text += c.Text
			continue
		}
		out = append(out, c)
	}
	return out
}

func suggestBlocks(doc Node, after string, blocks []Node) (Node, error) {
	if len(blocks) == 0 {
		return Node{}, fmt.Errorf("there are no blocks to add")
	}
	i := len(doc.Content)
	if after != "" {
		path, _, err := find(doc, after)
		if err != nil {
			return Node{}, err
		}
		i = path[0] + 1
	}
	content := append([]Node(nil), doc.Content[:i]...)
	content = append(content, blocks...)
	doc.Content = append(content, doc.Content[i:]...)
	return doc, nil
}
