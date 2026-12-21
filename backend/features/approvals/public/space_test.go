package public_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/approvals/public"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go/jetstream"
)

// The space's cards (forge 66g-3): a guest signed in on the guest host
// downloads a report shared with them and connects an account asked of
// them, never another guest's; the review page offers Join your space with
// the guest's personal invite, then Open your space once they joined.
func TestSpaceRoutes(t *testing.T) {
	f := setup(t)
	identity.SetGuestHosts(func(context.Context) []string { return []string{"chat.studio.test"} })
	t.Cleanup(func() { identity.SetGuestHosts(nil) })
	for name, fields := range map[string][]string{"cwClient": {"space", "spaceOpen:bool"}, "nexusSpaceMember": {"space", "user"}, "nexusInvite": {"space", "email", "kind", "status", "token", "revoked:bool"}} {
		var fs []map[string]any
		for _, fd := range fields {
			id, typ, _ := strings.Cut(fd, ":")
			if typ == "" {
				typ = "text"
			}
			fs = append(fs, map[string]any{"id": id, "name": id, "type": typ})
		}
		f.ok("entity.import", name, map[string]any{"entity": map[string]any{"id": name, "name": name, "fields": fs}})
		res := f.ok("entity.publish", name, map[string]any{"rev": 1})
		if _, err := f.p.WaitFor(context.Background(), features.LocalTenantID, entities.PublishedProjector, "entity."+name, res.Seq, 3*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	router := gin.New()
	public.Register(router, func() public.Deps {
		return public.Deps{Records: *f.deps, JetStream: func(context.Context, uint64) (jetstream.JetStream, error) { return f.js, nil },
			Now: func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now },
			Send: func(_ context.Context, l public.Link, to, code string) error {
				f.mu.Lock()
				f.codes = append(f.codes, code)
				f.mu.Unlock()
				return nil
			},
			SignIn: func(_ context.Context, tenant uint64, connection, returnTo, nonce string) (string, error) {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.started = append(f.started, [3]string{connection, returnTo, nonce})
				return "https://provider.example/authorize?state=h1_x", nil
			},
			SignedIn: func(_ context.Context, tenant uint64, connection string) (string, bool) {
				return "@beanthere", connection == "5151"
			},
			Guest: func(r *http.Request) (features.Principal, error) {
				if r.Header.Get("X-Test-Guest") == "" {
					return features.AnonymousPrincipal(), fmt.Errorf("no session")
				}
				return features.Principal{Kind: features.PrincipalUser, UserID: guestID, Guest: true}, nil
			}}
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	call := func(path string, signedIn bool) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if signedIn {
			req.Header.Set("X-Test-Guest", "1")
		}
		res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	doc := map[string]any{"format": 1, "doc": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "November"}}}}}}
	for id, v := range map[string]map[string]any{"sh1": {}, "sh2": {"guests": []string{"8"}}, "sh3": {"revoked": true}} {
		base := map[string]any{"title": "Bean There, November", "guests": []string{fmt.Sprint(guestID)}, "by": "1", "client": "bean", "doc": doc, "sharedAt": "2026-12-01T12:00:00Z", "revoked": false}
		for k, x := range v {
			base[k] = x
		}
		f.ok("record.create", id, map[string]any{"entity": "apprShare", "values": base})
	}
	f.ok("record.create", "cn1", map[string]any{"entity": "apprConnect", "values": map[string]any{"title": "Instagram", "guest": fmt.Sprint(guestID), "by": "1", "connection": "5151", "network": "instagram", "status": "asked"}})
	f.ok("record.create", "cn2", map[string]any{"entity": "apprConnect", "values": map[string]any{"title": "Other", "guest": "8", "by": "1", "connection": "5252", "status": "asked"}})
	time.Sleep(300 * time.Millisecond)

	if res := call(public.SpacePath+"1/s/sh1/docx", false); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session: %d", res.StatusCode)
	}
	res := call(public.SpacePath+"1/s/sh1/docx", true)
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.HasPrefix(string(b), "PK") {
		t.Fatalf("the Word file: %d", res.StatusCode)
	}
	for _, id := range []string{"sh2", "sh3", "nope"} {
		if res := call(public.SpacePath+"1/s/"+id+"/docx", true); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", id, res.StatusCode)
		}
	}
	if res := call(public.SpacePath+"1/connect/cn2", true); res.StatusCode != http.StatusNotFound || len(f.started) != 0 {
		t.Errorf("another guest's connect: %d %v", res.StatusCode, f.started)
	}
	res = call(public.SpacePath+"1/connect/cn1", true)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "https://provider.example/authorize?state=h1_x" || len(f.started) != 1 || f.started[0][1] != public.SpacePath+"1/connected/cn1" {
		t.Fatalf("connect: %d %s %v", res.StatusCode, res.Header.Get("Location"), f.started)
	}
	if res := call(public.SpacePath+"1/connected/cn1", true); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Errorf("connected: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, _, _ := data.Get(args(), *f.deps, "apprConnect", "cn1")
		if string(r["status"]) == `"connected"` {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not marked connected: %v", r)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// The review page: Join your space, then Open your space
	token := f.link("lnk1", map[string]any{"client": "bean"})
	f.ok("record.create", "bean", map[string]any{"entity": "cwClient", "values": map[string]any{"space": "cw-bean", "spaceOpen": true}})
	f.ok("record.create", "inv1", map[string]any{"entity": "nexusInvite", "values": map[string]any{"space": "cw-bean", "email": "priya@beanthere.example", "kind": "personal", "status": "ready", "token": "i1_" + strings.Repeat("k", 20), "revoked": false}})
	time.Sleep(300 * time.Millisecond)
	priya := browser()
	post(t, priya, srv.URL+"/r/"+token+"/code", nil)
	post(t, priya, srv.URL+"/r/"+token+"/verify", url.Values{"code": {f.lastCode()}})
	if _, body := get(t, priya, srv.URL+"/r/"+token); !strings.Contains(body, "Join your space") || !strings.Contains(body, "https://chat.studio.test/join/i1_"+strings.Repeat("k", 20)) {
		t.Fatalf("before joining: %s", body)
	}
	f.ok("record.create", fmt.Sprintf("cw-bean-%d", guestID), map[string]any{"entity": "nexusSpaceMember", "values": map[string]any{"space": "cw-bean", "user": fmt.Sprint(guestID)}})
	time.Sleep(300 * time.Millisecond)
	if _, body := get(t, priya, srv.URL+"/r/"+token); !strings.Contains(body, "Open your space") || !strings.Contains(body, "https://chat.studio.test/1/cw-bean/cw-bean-approvals") {
		t.Fatalf("after joining: %s", body)
	}
}
