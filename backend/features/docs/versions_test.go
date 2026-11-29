package docs

import (
	"slices"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

// Unnamed versions thin as they age: all of the last day, then one an hour
// for a week, a day for ninety days, a week after; named ones and the
// newest always stay (forge 35b-4).
func TestThin(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	vs := []Kept{
		{ID: "now", At: ago(time.Minute)},
		{ID: "today1", At: ago(2 * time.Hour)},
		{ID: "today2", At: ago(2*time.Hour + 10*time.Minute)},
		{ID: "d2-a", At: time.Date(2026, 11, 27, 9, 50, 0, 0, time.UTC)},
		{ID: "d2-b", At: time.Date(2026, 11, 27, 9, 20, 0, 0, time.UTC)}, // same hour: dropped
		{ID: "d2-c", At: time.Date(2026, 11, 27, 8, 20, 0, 0, time.UTC)},
		{ID: "m1-a", At: time.Date(2026, 11, 1, 18, 0, 0, 0, time.UTC)},
		{ID: "m1-b", At: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}, // same day: dropped
		{ID: "m1-named", At: time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC), Named: true},
		{ID: "y-a", At: time.Date(2026, 3, 4, 8, 0, 0, 0, time.UTC)},
		{ID: "y-b", At: time.Date(2026, 3, 3, 8, 0, 0, 0, time.UTC)}, // same ISO week: dropped
	}
	got := Thin(vs, now)
	slices.Sort(got)
	if want := []string{"d2-b", "m1-b", "y-b"}; !slices.Equal(got, want) {
		t.Errorf("Thin = %v, want %v", got, want)
	}
	// The newest stays even when old
	if got := Thin([]Kept{{ID: "old", At: ago(400 * 24 * time.Hour)}}, now); len(got) != 0 {
		t.Errorf("the only version was dropped: %v", got)
	}
}

// A version's diff is Text diff over both documents' derived Markdown,
// suggestions rejected.
func TestDiffDocuments(t *testing.T) {
	before := []byte(`{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Keep."}]},{"type":"paragraph","content":[{"type":"text","text":"Old."}]}]}}`)
	after := []byte(`{"format":1,"doc":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Keep."}]},{"type":"paragraph","content":[{"type":"text","text":"New."},{"type":"text","text":" Maybe.","marks":[{"type":"insertion","attrs":{"author":"7"}}]}]}]}}`)
	d := DiffDocuments(before, after)
	if d.Before != "Keep.\n\nOld.\n" || d.After != "Keep.\n\nNew.\n" {
		t.Fatalf("texts %q / %q", d.Before, d.After)
	}
	if len(d.Hunks) != 1 || d.Hunks[0].Before != "Old.\n" || d.Hunks[0].After != "New.\n" {
		t.Errorf("hunks %+v", d.Hunks)
	}
}

// A chip to a page is a link to it, so it is a backlink (forge 35b-4).
func TestChipLinks(t *testing.T) {
	doc, err := prosemirror.Parse([]byte(`{"type":"doc","content":[{"type":"paragraph","content":[
	 {"type":"chip","attrs":{"kind":"record","entity":"docsPage","id":"11"}},
	 {"type":"chip","attrs":{"kind":"record","entity":"crmContact","id":"12"}},
	 {"type":"chip","attrs":{"kind":"user","id":"13"}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := Links(doc); !slices.Equal(got, []string{"11"}) {
		t.Errorf("Links = %v", got)
	}
}
