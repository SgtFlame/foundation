package dashboards

import (
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// A time bucket's keys are named as a person reads them, not 2026-12-01.
func TestBucketLabels(t *testing.T) {
	key := func(s string) data.Group { b, _ := json.Marshal(s); return data.Group{Key: b} }
	for _, c := range []struct{ unit, key, want string }{
		{"month", "2026-12-01", "Dec 2026"},
		{"quarter", "2027-04-01", "Q2 2027"},
		{"year", "2027-01-01", "2027"},
		{"week", "2026-12-07", "Week of Dec 7"},
		{"day", "2026-12-09T00:00:00Z", "Dec 9 2026"},
	} {
		got := BucketLabels(c.unit, []data.Group{key(c.key)})
		if b, _ := json.Marshal(c.key); got[string(b)] != c.want {
			t.Errorf("%s %s is %q, want %q", c.unit, c.key, got[string(b)], c.want)
		}
	}
	if got := BucketLabels("month", []data.Group{{Key: json.RawMessage(`7`)}}); len(got) != 0 {
		t.Errorf("a key that is not a date was named: %v", got)
	}
}
