package installs

import "testing"

// A subject detail naming a list or an object gives it as JSON (forge 28m)
func TestFillJSON(t *testing.T) {
	data := map[string]any{"record": map[string]any{
		"title":     "Kick-off",
		"attendees": []any{map[string]any{"email": "ana@example.test", "response": "accepted"}},
		"ledBy":     []any{},
	}}
	for tmpl, want := range map[string]string{
		"{record.title}":     "Kick-off",
		"{record.attendees}": `[{"email":"ana@example.test","response":"accepted"}]`,
		"{record.ledBy}":     "[]",
		"{record.missing}":   "",
	} {
		if got := fill(tmpl, data); got != want {
			t.Errorf("fill(%s) = %s, want %s", tmpl, got, want)
		}
	}
}
