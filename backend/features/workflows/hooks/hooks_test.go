package workflowhooks

import "testing"

func TestParse(t *testing.T) {
	if tn, wf, sec, ok := Parse("12.3003.abc_DEF-1"); !ok || tn != 12 || wf != "3003" || sec != "abc_DEF-1" {
		t.Errorf("got %d %q %q %v", tn, wf, sec, ok)
	}
	for _, bad := range []string{"", "12.3003", "x.3003.s", "0.3003.s", "12.wf.s", "12..s", "12.3003."} {
		if _, _, _, ok := Parse(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}
