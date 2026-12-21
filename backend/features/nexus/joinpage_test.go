package nexus_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/bits"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/guest"
	"github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	nexuspublic "github.com/SgtFlame/foundation/backend/features/nexus/public"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const joinHost = "chat.example.test"

// guestTenants adds space guests to the application database as the
// tenant service does (its own tests cover the counting).
type guestTenants struct {
	tenantservice.Service
	db *gorm.DB
}

func (g guestTenants) AddGuest(args tenantservice.AddGuestArgs) tenantservice.AddGuestResponse {
	var u identity.User
	if g.db.Where("LOWER(email) = ?", args.Email).Limit(1).Find(&u); u.ID != 0 {
		var m identity.Membership
		if g.db.Where("tenant_id = ? AND user_id = ?", args.TenantID, u.ID).Limit(1).Find(&m); m.TenantID != 0 && m.Kind != identity.KindGuest {
			return tenantservice.AddGuestResponse{Common: features.OK(), UserID: u.ID, Member: true}
		}
		if m.TenantID != 0 {
			return tenantservice.AddGuestResponse{Common: features.OK(), UserID: u.ID}
		}
	}
	var n int64
	g.db.Model(&identity.Membership{}).Where("tenant_id = ? AND kind = ? AND via = ?", args.TenantID, identity.KindGuest, identity.ViaSpace).Count(&n)
	if args.Allowance > 0 && int(n) >= args.Allowance {
		return tenantservice.AddGuestResponse{Common: features.ServiceResponse{Code: http.StatusConflict, ErrorCode: "space_full", Message: "This space is full"}}
	}
	if u.ID == 0 {
		u = identity.User{Username: args.Email, Email: args.Email, DisplayName: args.Name, PasswordHash: "!guest"}
		g.db.Create(&u)
	}
	g.db.Create(&identity.Membership{TenantID: args.TenantID, UserID: u.ID, Kind: identity.KindGuest, Via: identity.ViaSpace})
	return tenantservice.AddGuestResponse{Common: features.OK(), UserID: u.ID}
}

type joinMail struct {
	mu   sync.Mutex
	sent []guest.Message
}

func (m *joinMail) send(_ context.Context, msg guest.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return nil
}

var sixDigits = regexp.MustCompile(`\b\d{6}\b`)

func (m *joinMail) codeFor(t *testing.T, email string) string {
	t.Helper()
	var got string
	until(t, "the code for "+email, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, s := range m.sent {
			if s.To == email {
				got = sixDigits.FindString(s.Body)
			}
		}
		return got != ""
	})
	return got
}

type joinAnswer struct {
	status  int
	body    map[string]any
	html    string
	header  http.Header
	cookies []*http.Cookie
}

func serveJoin(r *gin.Engine, method, host, path string, body any) joinAnswer {
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Host", host)
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	out := joinAnswer{status: w.Code, body: map[string]any{}, html: w.Body.String(), header: w.Header(), cookies: w.Result().Cookies()}
	_ = json.Unmarshal(w.Body.Bytes(), &out.body)
	return out
}

// Forge 68c-2: the join pages. Two processes serve them over one
// JetStream: the invite's page on the guest host only, /join?code=
// forwarding to it, a code mailed and checked, the guest added and
// joined with a guest session, a member joined with none, proof of work
// once an invite is asked for fast, and the Owners told when the space
// guests allowance is full.
func TestJoinPages(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := newStack(t)
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, identity.Models()...); err != nil {
		t.Fatal(err)
	}
	for _, u := range []identity.User{{Model: db.Model{ID: ana}, Username: "ana", Email: "ana@example.com", PasswordHash: "x"}} {
		gdb.Create(&u)
	}
	gdb.Create(&identity.Membership{TenantID: features.LocalTenantID, UserID: ana})
	identity.SetGuestHosts(func(context.Context) []string { return []string{joinHost} })
	t.Cleanup(func() { identity.SetGuestHosts(nil) })
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: ana, RoleID: authz.RoleOwner, Resource: "tenant:1"}); err != nil {
		t.Fatal(err)
	}
	box := &joinMail{}
	settings := nexuspublic.Settings{JoinsPerHour: 8, GuestAllowance: 2}
	deps := nexuspublic.Deps{Records: s.data,
		Guest: guest.Deps{DB: gdb, Signer: identity.NewSigner([]byte("0123456789abcdef0123456789abcdef")), JetStream: s.srv.JS(), Send: box.send,
			Configured: func(context.Context) bool { return true }},
		Tenants:    guestTenants{db: gdb},
		Settings:   func(context.Context, uint64) nexuspublic.Settings { return settings },
		TenantName: func(context.Context, uint64) string { return "Acme" },
	}
	var procs []*gin.Engine
	for range 2 {
		r := gin.New()
		nexuspublic.Register(r, func() nexuspublic.Deps { return deps })
		procs = append(procs, r)
	}

	s.ok(ana, "space.create", "pj", map[string]any{"name": "Beta testers", "description": "Early builds", "private": true})
	s.ok(ana, "invite.create", "pj", map[string]any{"kind": "open"})
	var token, code string
	until(t, "the invite", func() bool {
		for _, r := range s.find(ana, nexus.EntityInvite, map[string]any{"space": "pj"}) {
			token, code = str(r, "token"), str(r, "code")
		}
		return token != ""
	})

	// The pages
	if a := serveJoin(procs[0], http.MethodGet, joinHost, "/join/"+token, nil); a.status != 200 || !strings.Contains(a.html, "Beta testers") || !strings.Contains(a.html, "Acme") || !strings.Contains(a.header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("the invite's page: %d %s", a.status, a.html)
	}
	// off the guest host, the workbench's sends it there (forge 68h-1)
	if a := serveJoin(procs[0], http.MethodGet, "axiom.example.test", "/join/"+token+"?axv=v1", nil); a.status != 302 || a.header.Get("Location") != "https://"+joinHost+"/join/"+token+"?axv=v1" {
		t.Fatalf("the page off the guest host: %d %q", a.status, a.header.Get("Location"))
	}
	if a := serveJoin(procs[0], http.MethodGet, "axiom.example.test", "/join", nil); a.status != 302 || a.header.Get("Location") != "https://"+joinHost+"/join" {
		t.Fatalf("the code page off the guest host: %d %q", a.status, a.header.Get("Location"))
	}
	if a := serveJoin(procs[1], http.MethodGet, joinHost, "/join/i1_"+strings.Repeat("x", 43), nil); a.status != 404 {
		t.Fatalf("an unknown invite: %d", a.status)
	}
	if a := serveJoin(procs[1], http.MethodGet, joinHost, "/join?code="+strings.ToLower(code), nil); a.status != 303 || a.header.Get("Location") != "/join/"+token {
		t.Fatalf("a code: %d %q", a.status, a.header.Get("Location"))
	}
	if a := serveJoin(procs[1], http.MethodGet, joinHost, "/join?code=ZZZZZZZZ", nil); a.status != 404 || !strings.Contains(a.html, "No invite has that code") {
		t.Fatalf("a wrong code: %d", a.status)
	}
	// The same for the guest client, as JSON (forge 68g-1)
	if a := serveJoin(procs[0], http.MethodGet, joinHost, "/api/v1/guest/join/"+token, nil); a.status != 200 || a.body["space"] != "Beta testers" || a.body["tenant"] != "Acme" || a.body["token"] != token {
		t.Fatalf("the invite's card: %d %v", a.status, a.body)
	}
	if a := serveJoin(procs[0], http.MethodGet, joinHost, "/api/v1/guest/join/i1_"+strings.Repeat("x", 43), nil); a.status != 404 || a.body["errorCode"] != "no_invite" {
		t.Fatalf("an unknown invite's card: %d %v", a.status, a.body)
	}
	if a := serveJoin(procs[1], http.MethodGet, joinHost, "/api/v1/guest/join?code="+strings.ToLower(code), nil); a.status != 200 || a.body["token"] != token {
		t.Fatalf("a code's invite: %d %v", a.status, a.body)
	}
	if a := serveJoin(procs[1], http.MethodGet, joinHost, "/api/v1/guest/join?code=ZZZZZZZZ", nil); a.status != 404 {
		t.Fatalf("a wrong code's invite: %d", a.status)
	}
	if a := serveJoin(procs[1], http.MethodGet, "axiom.example.test", "/api/v1/guest/join/"+token, nil); a.status != 403 {
		t.Fatalf("the card off the guest host: %d", a.status)
	}

	// A guest joins: the code asked on one process, the join on the other
	api := "/api/v1/guest/join/" + token
	if a := serveJoin(procs[0], http.MethodPost, joinHost, api+"/code", map[string]any{"email": "Gil@Outside.org"}); a.status != 200 {
		t.Fatalf("asking a code: %d %v", a.status, a.body)
	}
	n := box.codeFor(t, "gil@outside.org")
	if a := serveJoin(procs[1], http.MethodPost, joinHost, api, map[string]any{"email": "gil@outside.org", "code": "000000"}); a.status < 400 {
		t.Fatalf("a wrong code joined: %d", a.status)
	}
	a := serveJoin(procs[1], http.MethodPost, joinHost, api, map[string]any{"email": "gil@outside.org", "code": n, "name": "Gil"})
	if a.status != 200 || a.body["status"] != "joined" || a.body["member"] != false {
		t.Fatalf("joining: %d %v", a.status, a.body)
	}
	var gil identity.User
	gdb.Where("email = ?", "gil@outside.org").First(&gil)
	session := false
	for _, c := range a.cookies {
		session = session || (c.Name == guest.AccessCookie && c.Value != "")
	}
	if !session || gil.DisplayName != "Gil" {
		t.Fatalf("Gil's session %v and user %+v", session, gil)
	}
	if m := s.get(ana, nexus.EntitySpaceMember, fmt.Sprint("pj-", gil.ID)); str(m, "status") != "active" || str(m, "role") != "writer" {
		t.Fatalf("Gil's membership: %s", m)
	}

	// A member joins with no guest session
	serveJoin(procs[0], http.MethodPost, joinHost, api+"/code", map[string]any{"email": "ana@example.com"})
	a = serveJoin(procs[0], http.MethodPost, joinHost, api, map[string]any{"email": "ana@example.com", "code": box.codeFor(t, "ana@example.com")})
	if a.status != 200 || a.body["member"] != true || len(a.cookies) != 0 {
		t.Fatalf("a member joining: %d %v %v", a.status, a.body, a.cookies)
	}

	// Past the space guests allowance (2): refused, the Owner told
	serveJoin(procs[1], http.MethodPost, joinHost, api+"/code", map[string]any{"email": "maya@outside.org"})
	if a := serveJoin(procs[0], http.MethodPost, joinHost, api, map[string]any{"email": "maya@outside.org", "code": box.codeFor(t, "maya@outside.org")}); a.status != 200 {
		t.Fatalf("Maya, the second guest: %d %v", a.status, a.body)
	}
	serveJoin(procs[1], http.MethodPost, joinHost, api+"/code", map[string]any{"email": "lee@outside.org"})
	if a := serveJoin(procs[0], http.MethodPost, joinHost, api, map[string]any{"email": "lee@outside.org", "code": box.codeFor(t, "lee@outside.org")}); a.status != 409 || a.body["message"] != "This space is full" {
		t.Fatalf("Lee past the allowance: %d %v", a.status, a.body)
	}
	until(t, "Ana told", func() bool {
		v, _, fail := s.subs.Once(user(ana), notifications.MineQuery, []byte("{}"))
		if fail != nil {
			t.Fatal(fail.Message)
		}
		b, _ := json.Marshal(v)
		return strings.Contains(string(b), "Your spaces are full")
	})

	// Asked for fast, the invite wants proof of work first; a stamp works once
	var challenge map[string]any
	for i := 0; challenge == nil && i < 12; i++ {
		a := serveJoin(procs[i%2], http.MethodPost, joinHost, api+"/code", map[string]any{"email": fmt.Sprintf("p%d@outside.org", i)})
		if a.status == http.StatusPreconditionRequired {
			challenge = a.body
		}
	}
	if challenge == nil || challenge["errorCode"] != "challenge" {
		t.Fatalf("no challenge: %v", challenge)
	}
	stamp, diff := challenge["stamp"].(string), int(challenge["difficulty"].(float64))
	solution := solve(stamp, diff)
	if a := serveJoin(procs[0], http.MethodPost, joinHost, api+"/code", map[string]any{"email": "kai@outside.org", "stamp": stamp, "solution": solution}); a.status != 200 {
		t.Fatalf("with the work done: %d %v", a.status, a.body)
	}
	if a := serveJoin(procs[1], http.MethodPost, joinHost, api+"/code", map[string]any{"email": "rui@outside.org", "stamp": stamp, "solution": solution}); a.status != http.StatusPreconditionRequired {
		t.Fatalf("a stamp used twice: %d", a.status)
	}
}

func solve(stamp string, difficulty int) string {
	for n := 0; ; n++ {
		s := fmt.Sprint(n)
		sum := sha256.Sum256([]byte(stamp + ":" + s))
		z := 0
		for _, b := range sum {
			if b == 0 {
				z += 8
				continue
			}
			z += bits.LeadingZeros8(b)
			break
		}
		if z >= difficulty {
			return s
		}
	}
}
