package liveclient

import (
	"encoding/hex"
	"slices"
	"testing"
)

// The updates are Yjs's own, byte for byte (written by yjs 13 for the same
// typing), so a browser in the room reads them; ones of any other kind are
// refused.
func TestUpdatesAreYjs(t *testing.T) {
	all := []run{{7, 0, "Hello there. "}, {300, 0, "Bo here. "}}
	for name, c := range map[string]struct {
		runs []run
		want string
	}{
		"the first words":     {[]run{{7, 0, "Hello "}}, "010107000401086d61726b646f776e0648656c6c6f2000"},
		"more":                {[]run{{7, 6, "there. "}}, "010107068407050774686572652e2000"},
		"everything together": {all, "0201ac02000401086d61726b646f776e09426f20686572652e200107000401086d61726b646f776e0d48656c6c6f2074686572652e2000"},
	} {
		got := encodeUpdate(c.runs)
		if hex.EncodeToString(got) != c.want {
			t.Errorf("%s: %x, yjs writes %s", name, got, c.want)
		}
		back, err := decodeUpdate(got)
		slices.SortFunc(back, func(a, b run) int { return int(a.by) - int(b.by) })
		if err != nil || !slices.Equal(back, c.runs) {
			t.Errorf("%s read back: %v, %v", name, back, err)
		}
	}
	// A deletion, as an editor makes one
	foreign, _ := hex.DecodeString("0001070100" + "03")
	if _, err := decodeUpdate(foreign); err == nil {
		t.Error("an editor's update was read as one of ours")
	}
	if runs, err := decodeUpdate([]byte{0, 0}); err != nil || len(runs) != 0 {
		t.Errorf("an empty update: %v, %v", runs, err)
	}
}
