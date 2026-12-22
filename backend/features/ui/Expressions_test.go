package ui

import (
	"reflect"
	"testing"
)

// An expression kept compiled answers as one compiled anew, also when what
// it reads has another type this time, and one that does not compile is
// still refused.
func TestExpressionsAreKept(t *testing.T) {
	programs.by = nil
	for _, c := range []struct {
		src  string
		env  map[string]any
		want any
	}{
		{`row ?? "none"`, map[string]any{"row": nil}, "none"},
		{`row ?? "none"`, map[string]any{"row": "a"}, "a"},
		{`row + row`, map[string]any{"row": "a"}, "aa"},
		{`row + row`, map[string]any{"row": 2}, 4},
		{`props.n + 1`, map[string]any{"props": map[string]any{"n": 1}}, 2},
		{`props.n + 1`, map[string]any{"props": map[string]any{"n": 1.5}}, 2.5},
		{`props.n + 1`, map[string]any{"props": map[string]any{"n": 1.5}, "row": 1}, 2.5},
	} {
		for range 2 {
			if got, err := evalExpression(c.src, c.env); err != nil || !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s over %v = %v, %v; want %v", c.src, c.env, got, err, c.want)
			}
		}
	}
	if n := len(programs.by); n != 6 {
		t.Errorf("%d programs kept, want one per expression and types", n)
	}
	for range 2 {
		if _, err := evalExpression(`nobody + 1`, map[string]any{"row": 1}); err == nil {
			t.Error("a name it may not read")
		}
	}
}
