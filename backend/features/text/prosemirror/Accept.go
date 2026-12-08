package prosemirror

import "strings"

// AcceptSuggestions accepts the suggestions whose id match keeps (forge
// 62m-2a: a page keeper's edit, applied as its own suggestions accepted at
// once): their inserted text loses its mark, the text they suggested
// removing goes, and a block they emptied goes whole. Other suggestions
// stay as they are.
func AcceptSuggestions(doc Node, match func(id string) bool) Node {
	return accept(doc, match)
}

// SuggestionsBy matches a suggestion id made for by: its own id or one of
// its edits' (<id>.<n>).
func SuggestionsBy(by SuggestedBy) func(id string) bool {
	return func(id string) bool { return id == by.ID || strings.HasPrefix(id, by.ID+".") }
}

func markID(m Mark) string {
	id, _ := m.Attrs["id"].(string)
	return id
}

func matching(marks []Mark, typ string, match func(string) bool) bool {
	for _, m := range marks {
		if m.Type == typ && match(markID(m)) {
			return true
		}
	}
	return false
}

func withoutMatching(marks []Mark, typ string, match func(string) bool) []Mark {
	var out []Mark
	for _, m := range marks {
		if !(m.Type == typ && match(markID(m))) {
			out = append(out, m)
		}
	}
	return out
}

func accept(n Node, match func(string) bool) Node {
	if len(n.Content) == 0 {
		return n
	}
	out := n
	out.Content = make([]Node, 0, len(n.Content))
	for _, c := range n.Content {
		if c.Type == "text" {
			if matching(c.Marks, MarkDeletion, match) {
				continue
			}
			c.Marks = withoutMatching(c.Marks, MarkInsertion, match)
			if len(c.Marks) == 0 {
				c.Marks = nil
			}
			if k := len(out.Content); k > 0 && out.Content[k-1].Type == "text" && sameMarkList(out.Content[k-1].Marks, c.Marks) {
				out.Content[k-1].Text += c.Text
				continue
			}
			out.Content = append(out.Content, c)
			continue
		}
		emptied := c.Type != "text" && len(c.Content) > 0 && deletedBy(c, match)
		if emptied {
			continue // a block all of whose text it removed goes whole
		}
		out.Content = append(out.Content, accept(c, match))
	}
	if len(out.Content) == 0 {
		out.Content = nil
	}
	return out
}

// deletedBy tells whether all of a block's text is suggested removed by
// the matching suggestions (and it has some).
func deletedBy(n Node, match func(string) bool) bool {
	texts := 0
	var all func(n Node) bool
	all = func(n Node) bool {
		if n.Type == "text" {
			texts++
			return matching(n.Marks, MarkDeletion, match)
		}
		for _, c := range n.Content {
			if !all(c) {
				return false
			}
		}
		return true
	}
	return all(n) && texts > 0
}
