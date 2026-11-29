package prosemirror

import (
	"errors"
	"testing"
)

const suggested = `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[
 {"type":"text","text":"The "},
 {"type":"text","text":"quick ","marks":[{"type":"deletion","attrs":{"author":"2","id":"d1"}}]},
 {"type":"text","text":"slow ","marks":[{"type":"insertion","attrs":{"author":"2","id":"i1"}}]},
 {"type":"text","text":"fox"}]}]}}`

// The derived text reads suggestions rejected (forge 35b-3).
func TestDerivedTextRejectsSuggestions(t *testing.T) {
	doc, err := Parse([]byte(suggested))
	if err != nil {
		t.Fatal(err)
	}
	if got := PlainText(doc); got != "The quick fox" {
		t.Errorf("plain text %q", got)
	}
	if got := Markdown(doc); got != "The quick fox\n" {
		t.Errorf("markdown %q", got)
	}
}

// Only suggestions may change in a suggest-only save.
func TestSuggestionsOnly(t *testing.T) {
	plain := `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"The quick fox"}]}]}}`
	if err := SuggestionsOnly([]byte(plain), []byte(suggested)); err != nil {
		t.Errorf("adding suggestions was refused: %v", err)
	}
	if err := SuggestionsOnly([]byte(suggested), []byte(plain)); err != nil {
		t.Errorf("rejecting suggestions was refused: %v", err)
	}
	accepted := `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"The slow fox"}]}]}}`
	if err := SuggestionsOnly([]byte(suggested), []byte(accepted)); !errors.Is(err, ErrNotSuggestion) {
		t.Errorf("accepting was allowed: %v", err)
	}
	edited := `{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"The quick dog"}]}]}}`
	if err := SuggestionsOnly([]byte(plain), []byte(edited)); !errors.Is(err, ErrNotSuggestion) {
		t.Errorf("a plain edit was allowed: %v", err)
	}
}
