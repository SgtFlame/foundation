package guest_test

import (
	"encoding/base64"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/identity/guest"
)

// Forge 68d-2: a guest sets their name, picture, zone and digest, the same
// in every tenant; bad values are refused and nothing changes without a
// session.
func TestGuestAccount(t *testing.T) {
	f := newFixture(t)
	access := cookie(f.signIn(1), guest.AccessCookie)
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n0000"))
	a := f.post(0, guestHost, "account", map[string]any{"name": " Gil Moreau ", "avatar": png, "zone": "Europe/Paris", "digest": true}, access)
	acc, _ := a.body["account"].(map[string]any)
	if a.status != 200 || acc["name"] != "Gil Moreau" || acc["avatar"] != png || acc["zone"] != "Europe/Paris" || acc["digest"] != true {
		t.Fatalf("saving: %d %v", a.status, a.body)
	}
	for _, bad := range []map[string]any{
		{"name": ""}, {"zone": "Mars/Olympus"}, {"avatar": "https://example.com/me.png"},
		{"avatar": "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("GIF89a......"))},
	} {
		if r := f.post(0, guestHost, "account", bad, access); r.status != 400 {
			t.Errorf("%v: %d %v", bad, r.status, r.body)
		}
	}
	if r := f.post(0, guestHost, "account", map[string]any{"digest": false}); r.status != 401 {
		t.Fatalf("without a session: %d", r.status)
	}
	// Only what is sent changes
	r := f.post(1, guestHost, "account", map[string]any{"digest": false}, access)
	acc, _ = r.body["account"].(map[string]any)
	if acc["digest"] != false || acc["name"] != "Gil Moreau" {
		t.Fatalf("turning the digest off: %v", r.body)
	}
}
