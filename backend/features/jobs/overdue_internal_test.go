package jobs

import (
	"testing"
	"time"
)

func TestDueAfter(t *testing.T) {
	for _, c := range []struct{ pattern, zone, after, want string }{
		{"@every 24h0m0s", "", "2026-12-25T06:43:53Z", "2026-12-26T06:43:53Z"},
		{"0 30 6 * * *", "", "2026-12-25T06:29:59Z", "2026-12-25T06:30:00Z"},
		{"0 30 6 * * *", "", "2026-12-25T06:30:00.2Z", "2026-12-26T06:30:00Z"},
		{"0 0 8 * * *", "America/Chicago", "2026-12-25T14:00:01Z", "2026-12-26T14:00:00Z"},
		// 02:30 does not come on March 14 2027 in Chicago
		{"0 30 2 * * *", "America/Chicago", "2027-03-13T12:00:00Z", "2027-03-15T07:30:00Z"},
		{"nonsense", "", "2026-12-25T06:43:53Z", ""},
	} {
		after, _ := time.Parse(time.RFC3339, c.after)
		var want time.Time
		if c.want != "" {
			want, _ = time.Parse(time.RFC3339, c.want)
		}
		if got := dueAfter(c.pattern, c.zone, after); !got.Equal(want) {
			t.Errorf("%s %s after %s: %s, want %s", c.pattern, c.zone, c.after, got.UTC(), c.want)
		}
	}
}
