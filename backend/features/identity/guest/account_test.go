package guest_test

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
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
	a := f.post(0, guestHost, "account", map[string]any{"name": " Gil Moreau ", "avatar": png, "zone": "Europe/Paris", "digest": "weekly", "digestDay": 3}, access)
	acc, _ := a.body["account"].(map[string]any)
	if a.status != 200 || acc["name"] != "Gil Moreau" || acc["avatar"] != png || acc["zone"] != "Europe/Paris" || acc["digest"] != "weekly" || acc["digestDay"] != float64(3) {
		t.Fatalf("saving: %d %v", a.status, a.body)
	}
	for _, bad := range []map[string]any{
		{"name": ""}, {"zone": "Mars/Olympus"}, {"digest": "monthly"}, {"digestDay": 7}, {"avatar": "https://example.com/me.png"},
		{"avatar": "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("GIF89a......"))},
	} {
		if r := f.post(0, guestHost, "account", bad, access); r.status != 400 {
			t.Errorf("%v: %d %v", bad, r.status, r.body)
		}
	}
	if r := f.post(0, guestHost, "account", map[string]any{"digest": "off"}); r.status != 401 {
		t.Fatalf("without a session: %d", r.status)
	}
	// Only what is sent changes
	r := f.post(1, guestHost, "account", map[string]any{"digest": "off"}, access)
	acc, _ = r.body["account"].(map[string]any)
	if acc["digest"] != "off" || acc["name"] != "Gil Moreau" {
		t.Fatalf("turning the digest off: %v", r.body)
	}
}

// Forge 68d-2: the link in a digest opens the guest's digest settings
// without signing in, on the guest host only, and saves another frequency
// or turns it off; a forged token opens nothing.
func TestDigestLink(t *testing.T) {
	f := newFixture(t)
	access := cookie(f.signIn(1), guest.AccessCookie)
	acc, _ := f.post(0, guestHost, "account", map[string]any{}, access).body["account"].(map[string]any)
	id, _ := strconv.ParseUint(fmt.Sprint(acc["id"]), 10, 64)
	tok, err := guest.DigestToken(t.Context(), f.deps.JetStream, id)
	if err != nil {
		t.Fatal(err)
	}
	page := func(proc int, method, host, token string, form url.Values) (int, string) {
		req := httptest.NewRequest(method, "/digest/"+token, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Forwarded-Host", host)
		w := httptest.NewRecorder()
		f.procs[proc].ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if code, body := page(0, http.MethodGet, guestHost, tok, nil); code != 200 || !strings.Contains(body, `value="daily" checked`) {
		t.Fatalf("the page: %d %s", code, body)
	}
	if code, _ := page(0, http.MethodGet, "app.example.test", tok, nil); code != 404 {
		t.Fatalf("on another host: %d", code)
	}
	if code, _ := page(0, http.MethodGet, guestHost, fmt.Sprintf("%d.00000000000000000000000000000000", id), nil); code != 404 {
		t.Fatalf("a forged token: %d", code)
	}
	code, body := page(1, http.MethodPost, guestHost, tok, url.Values{"digest": {"weekly"}, "digestDay": {"5"}})
	if code != 200 || !strings.Contains(body, "Saved.") || !strings.Contains(body, `value="weekly" checked`) || !strings.Contains(body, `value="5" selected`) {
		t.Fatalf("saving: %d %s", code, body)
	}
	if code, body := page(0, http.MethodPost, guestHost, tok, url.Values{"digest": {"off"}}); code != 200 || !strings.Contains(body, `value="off" checked`) {
		t.Fatalf("turning it off: %d %s", code, body)
	}
}
