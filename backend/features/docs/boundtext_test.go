package docs

import (
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/records"
)

// Bound cells read as a person reads them, the same as bound.ts writes them.
func TestBoundCellText(t *testing.T) {
	for _, c := range []struct {
		f    records.Field
		raw  string
		want string
	}{
		{records.Field{Type: "money", Currency: "USD"}, `"1200.00"`, "$1,200"},
		{records.Field{Type: "money", Currency: "USD"}, `"1234567.5"`, "$1,234,567.50"},
		{records.Field{Type: "money", Currency: "EUR"}, `"-12.5"`, "-€12.50"},
		{records.Field{Type: "money", Currency: "CHF"}, `"900"`, "900 CHF"},
		{records.Field{Type: "date"}, `"2026-12-08"`, "Dec 8, 2026"},
		{records.Field{Type: "dateTime"}, `"2026-12-08T20:14:31.132844104Z"`, "Dec 8, 2026, 20:14 UTC"},
		{records.Field{Type: "dateTime"}, `"2026-12-08T14:14:00-06:00"`, "Dec 8, 2026, 20:14 UTC"},
		{records.Field{Type: "dateTime"}, `"soon"`, "soon"},
	} {
		if got := CellText(c.f, json.RawMessage(c.raw), nil); got != c.want {
			t.Errorf("%s %s is %q, want %q", c.f.Type, c.raw, got, c.want)
		}
	}
	if got := figureText(records.Field{Type: "money", Currency: "USD"}, "sum", json.RawMessage(`"4500.00"`)); got != "$4,500" {
		t.Errorf("a money sum is %q", got)
	}
}
