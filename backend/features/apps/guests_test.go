package apps

import "testing"

// Forge 68d-1: an app's command is sent by a guest only when a role
// guests may hold has its action.
func TestForGuests(t *testing.T) {
	m := Manifest{Roles: []Role{
		{ID: "guest", Guests: true, Actions: []string{"entity:msg.create", "entity:vote.*"}},
		{ID: "admin", Actions: []string{"entity:channel.*"}},
	}}
	for action, want := range map[string]bool{
		"entity:msg.create": true, "entity:msg.delete": false, "entity:vote.update": true,
		"entity:channel.update": false, "": false, "record.read": false,
	} {
		if got := m.ForGuests(action); got != want {
			t.Errorf("%q: %v, want %v", action, got, want)
		}
	}
}
