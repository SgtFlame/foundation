package changes

import "testing"

func TestBackTitle(t *testing.T) {
	first := backTitle("Beta form")
	second := backTitle(first)
	if first != "Take back: Beta form" || second != "Make again: Beta form" || backTitle(second) != first {
		t.Errorf("%q, then %q, then %q", first, second, backTitle(second))
	}
}
