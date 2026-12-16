package nexus_test

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	gtmjoin "github.com/SgtFlame/foundation/backend/features/gtm/join"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	nexuspublic "github.com/SgtFlame/foundation/backend/features/nexus/public"
	"github.com/gin-gonic/gin"
)

// Forge 68u-1: an invite names consent topics, which the join card and
// page ask about; a join carrying a landing page's visitor or ticked
// topics is told to the Go to market app with only the invite's topics
// ticked and a well-formed visitor and page; a join with neither is not;
// and a landing page links only to open invites that still work.
func TestJoinFromLandingPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := newStack(t)
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, identity.Models()...); err != nil {
		t.Fatal(err)
	}
	identity.SetGuestHosts(func(context.Context) []string { return []string{joinHost} })
	t.Cleanup(func() { identity.SetGuestHosts(nil) })
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: ana, RoleID: authz.RoleOwner, Resource: "tenant:1"}); err != nil {
		t.Fatal(err)
	}
	box := &joinMail{}
	var mu sync.Mutex
	var told []nexuspublic.Joined
	deps := nexuspublic.Deps{Records: s.data,
		Guest: guest.Deps{DB: gdb, Signer: identity.NewSigner([]byte("0123456789abcdef0123456789abcdef")), JetStream: s.srv.JS(), Send: box.send,
			Configured: func(context.Context) bool { return true }},
		Tenants: guestTenants{db: gdb},
		Topics: func(_ context.Context, tenant uint64, ids []string) []nexuspublic.Topic {
			var out []nexuspublic.Topic
			for _, id := range ids {
				if id == "news" {
					out = append(out, nexuspublic.Topic{ID: "news", Name: "Product news", Text: "A monthly email about what is new"})
				}
			}
			return out
		},
		Joined: func(_ context.Context, j nexuspublic.Joined) {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, j)
		},
	}
	r := gin.New()
	nexuspublic.Register(r, func() nexuspublic.Deps { return deps })

	s.ok(ana, "space.create", "lj", map[string]any{"name": "Brightline beta"})
	s.ok(ana, "invite.create", "lj", map[string]any{"kind": "open", "topics": []string{"news", "events"}})
	s.refused(ana, "invite.create", "lj", map[string]any{"kind": "open", "topics": []string{"not a topic id"}}, "consent topic")
	var token, id string
	until(t, "the invite", func() bool {
		for _, rec := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "lj"}) {
			token, id = str(rec, "token"), str(rec, "_id")
		}
		return token != ""
	})

	// the card and the page ask about the topics the app still offers
	if a := serveJoin(r, http.MethodGet, joinHost, "/api/v1/guest/join/"+token, nil); a.status != 200 || fmt.Sprint(a.body["topics"]) != "[map[id:news name:Product news text:A monthly email about what is new]]" {
		t.Fatalf("the card's topics: %d %v", a.status, a.body["topics"])
	}
	if a := serveJoin(r, http.MethodGet, joinHost, "/join/"+token, nil); !strings.Contains(a.html, `value="news"`) || !strings.Contains(a.html, "Product news") {
		t.Fatalf("the page asks no topics:\n%s", a.html)
	}

	join := func(email string, body map[string]any) {
		t.Helper()
		api := "/api/v1/guest/join/" + token
		serveJoin(r, http.MethodPost, joinHost, api+"/code", map[string]any{"email": email})
		body["email"], body["code"] = email, box.codeFor(t, email)
		if a := serveJoin(r, http.MethodPost, joinHost, api, body); a.status != 200 {
			t.Fatalf("%s joining: %d %v", email, a.status, a.body)
		}
	}
	vid := "v0123456789abcdef0123"
	join("lee@outside.org", map[string]any{"name": "Lee", "visitor": vid, "page": "https://axiom.test/p/1/beta?utm_source=hn#join", "consents": []string{"news", "events", "spam"}})
	join("kim@outside.org", map[string]any{"name": "Kim"})                                                                      // no visitor, nothing ticked
	join("mo@outside.org", map[string]any{"visitor": "x<script>", "page": "javascript:alert(1)", "consents": []string{"news"}}) // a bad visitor and page dropped
	mu.Lock()
	defer mu.Unlock()
	if len(told) != 2 {
		t.Fatalf("told %d joins, want 2: %+v", len(told), told)
	}
	lee, mo := told[0], told[1]
	if lee.Email != "lee@outside.org" || lee.Name != "Lee" || lee.Visitor != vid || lee.Page != "https://axiom.test/p/1/beta" || lee.SpaceName != "Brightline beta" ||
		lee.Invite != id || lee.Membership != fmt.Sprint("lj-", lee.User) || !slices.Equal(lee.Consents, []string{"news", "events"}) || lee.Status != "joined" || lee.Member {
		t.Errorf("Lee's join: %+v", lee)
	}
	if mo.Visitor != "" || mo.Page != "" || !slices.Equal(mo.Consents, []string{"news"}) {
		t.Errorf("Mo's join: %+v", mo)
	}
	if args := gtmjoin.Args(lee); args["user"] != fmt.Sprint(lee.User) || args["space"] != "lj" {
		t.Errorf("the command's args: %v", args)
	}

	// landing pages link only to open invites that still work
	s.ok(ana, "invite.create", "lj", map[string]any{"kind": "open", "maxUses": 1})
	s.ok(ana, "invite.create", "lj", map[string]any{"email": "pat@outside.org"})
	var used, personal string
	until(t, "the other invites", func() bool {
		for _, rec := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "lj"}) {
			switch {
			case str(rec, "kind") == "personal":
				personal = str(rec, "_id")
			case str(rec, "_id") != id:
				used = str(rec, "_id")
			}
		}
		return used != "" && personal != ""
	})
	join2 := func() {
		old := token
		for _, rec := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "lj"}) {
			if str(rec, "_id") == used {
				token = str(rec, "token")
			}
		}
		join("ida@outside.org", map[string]any{})
		token = old
	}
	join2()
	ctx := context.Background()
	until(t, "the invite used up", func() bool { return fmt.Sprint(s.get(ana, nexus.EntityInvite, used)["uses"]) == "1" })
	links := gtmjoin.Links(ctx, s.data, features.LocalTenantID, []string{joinHost}, []string{id, used, personal, "nope"}, time.Now())
	if links[id] != "https://"+joinHost+"/join/"+token || len(links) != 1 {
		t.Errorf("join links: %v", links)
	}
	if l := gtmjoin.Links(ctx, s.data, features.LocalTenantID, nil, []string{id}, time.Now()); len(l) != 0 {
		t.Errorf("without a guest host: %v", l)
	}
	if l := gtmjoin.Links(ctx, s.data, features.LocalTenantID, []string{joinHost}, []string{id}, time.Now().Add(31*24*time.Hour)); len(l) != 0 {
		t.Errorf("once expired: %v", l)
	}
}
