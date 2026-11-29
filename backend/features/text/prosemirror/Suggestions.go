package prosemirror

import (
	"bytes"
	"encoding/json"
	"errors"
)

// The marks of suggesting mode (forge 35b-3): text someone suggested adding
// carries insertion, text they suggested removing carries deletion (and
// stays in the document until accepted); both with {author, time, id}.
// An insertion with block set (35b-5) is part of blocks suggested whole,
// which rejecting removes whole.
const (
	MarkInsertion = "insertion"
	MarkDeletion  = "deletion"
)

// RejectSuggestions is the document as it reads with every suggestion
// rejected: suggested text dropped, text suggested for deletion kept
// without its mark, neighbouring text with the same marks joined. The
// derived Markdown and plain text read this, so search and the model never
// see text nobody has accepted.
func RejectSuggestions(doc Node) Node {
	return reject(doc)
}

func reject(n Node) Node {
	out := n
	out.Marks = withoutMark(n.Marks, MarkDeletion)
	if len(n.Content) == 0 {
		return out
	}
	out.Content = make([]Node, 0, len(n.Content))
	for _, c := range n.Content {
		if c.Type == "text" && hasMark(c.Marks, MarkInsertion) {
			continue
		}
		if c.Type != "text" && suggestedBlock(c) {
			continue // a block suggested whole goes whole (35b-5)
		}
		c = reject(c)
		if k := len(out.Content); k > 0 && c.Type == "text" && out.Content[k-1].Type == "text" && sameMarkList(out.Content[k-1].Marks, c.Marks) {
			out.Content[k-1].Text += c.Text
			continue
		}
		out.Content = append(out.Content, c)
	}
	if len(out.Content) == 0 {
		out.Content = nil
	}
	return out
}

// suggestedBlock tells whether a block was suggested whole (forge 35b-5:
// docs.suggest's blocks): it has text, all of it inserted with the
// insertion mark's block set.
func suggestedBlock(n Node) bool {
	texts := 0
	var all func(n Node) bool
	all = func(n Node) bool {
		if n.Type == "text" {
			texts++
			for _, m := range n.Marks {
				if m.Type == MarkInsertion && m.Attrs["block"] == true {
					return true
				}
			}
			return false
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

func hasMark(marks []Mark, typ string) bool {
	for _, m := range marks {
		if m.Type == typ {
			return true
		}
	}
	return false
}

func withoutMark(marks []Mark, typ string) []Mark {
	if !hasMark(marks, typ) {
		return marks
	}
	var out []Mark
	for _, m := range marks {
		if m.Type != typ {
			out = append(out, m)
		}
	}
	return out
}

func sameMarkList(a, b []Mark) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}

// ErrNotSuggestion is what SuggestionsOnly refuses with.
var ErrNotSuggestion = errors.New("the change is not only suggestions")

// SuggestionsOnly tells whether next differs from prev only by
// suggestions: both read the same with every suggestion rejected. A
// suggest-only writer's save (a Commenter's, 35b-3) must pass it; adding,
// widening or rejecting suggestions passes, accepting one or editing plain
// text does not; nor does changing what a document file keeps beside its
// doc (page setup, headers and footers).
func SuggestionsOnly(prev, next []byte) error {
	if !bytes.Equal(besideDoc(prev), besideDoc(next)) {
		return ErrNotSuggestion
	}
	a, err := Parse(prev)
	if err != nil {
		return err
	}
	b, err := Parse(next)
	if err != nil {
		return err
	}
	ja, _ := json.Marshal(RejectSuggestions(a))
	jb, _ := json.Marshal(RejectSuggestions(b))
	if !bytes.Equal(ja, jb) {
		return ErrNotSuggestion
	}
	return nil
}

// besideDoc is a document file's fields but its doc, as compact JSON (a
// bare doc has none).
func besideDoc(file []byte) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(file, &fields) != nil || fields["format"] == nil {
		return nil
	}
	delete(fields, "doc")
	out := map[string]any{}
	for k, v := range fields {
		var x any
		_ = json.Unmarshal(v, &x)
		out[k] = x
	}
	b, _ := json.Marshal(out)
	return b
}
