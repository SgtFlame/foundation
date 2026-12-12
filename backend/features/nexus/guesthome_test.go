package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	appimpl "github.com/SgtFlame/foundation/backend/features/apps/services/appservice/impl"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/guest/home"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/subscribe"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"gorm.io/gorm"
)

// homeSink keeps guest.home's last result.
type homeSink struct {
	mu   sync.Mutex
	last home.Result
	fail *features.ServiceResponse
}

func (h *homeSink) set(v any) {
	raw, _ := json.Marshal(v)
	var r home.Result
	_ = json.Unmarshal(raw, &r)
	h.mu.Lock()
	h.last = r
	h.mu.Unlock()
}
func (h *homeSink) Snapshot(data any, _ live.Position) { h.set(data) }
func (h *homeSink) Change(d live.Delta, _ live.Position) {
	if d.Op == "replace" {
		var v any
		_ = json.Unmarshal(d.Value, &v)
		h.set(v)
	}
}
func (h *homeSink) Failed(resp features.ServiceResponse) {
	h.mu.Lock()
	h.fail = &resp
	h.mu.Unlock()
}
func (h *homeSink) get() home.Result {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last
}

// Forge 68d-2: guest.home merges the tenants a guest is in, follows their
// unread counts, and drops a tenant they leave.
func TestGuestHome(t *testing.T) {
	const gil = uint64(31)
	var mu sync.Mutex
	const other = uint64(5)
	tenants := map[uint64]string{1: "Acme", other: "Zenith"}
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		_, ok := tenants[tenant]
		return ok && user == gil, nil
	})
	t.Cleanup(func() { authz.SetGuests(nil) })
	s := newStack(t)
	home.Contribute(s.reg, func() home.Deps {
		return home.Deps{Subscriptions: s.subs, Refresh: 200 * time.Millisecond, Settle: 20 * time.Millisecond,
			Tenants: func(context.Context, uint64) ([]identity.GuestTenant, error) {
				mu.Lock()
				defer mu.Unlock()
				var out []identity.GuestTenant
				for id, name := range tenants {
					out = append(out, identity.GuestTenant{ID: id, Name: name})
				}
				return out, nil
			}}
	})
	// Nexus in a second tenant, where Ana is the Owner and makes a space
	svc := appimpl.New(appimpl.WithDeps(func() appimpl.Deps {
		return appimpl.Deps{Projections: s.p, DB: s.install.DB, Bus: s.bus, Subscriptions: s.subs, Registry: s.reg}
	}))
	if err := nexus.Seed(features.ServiceArgs{Ctx: t.Context(), Principal: features.ServicePrincipal(other)}, s.p, svc, s.bus); err != nil {
		t.Fatal(err)
	}
	if err := s.jobs.Serve(other); err != nil {
		t.Fatal(err)
	}
	until(t, "Nexus running in the second tenant", func() bool {
		_, ok := installs.Running(t.Context(), s.p, other, nexus.AppID)
		return ok
	})
	var otherUser uint64
	until(t, "the app's roles in the second tenant", func() bool {
		roles, _ := s.pol.Roles()
		for id, r := range roles {
			if r.App == nexus.AppID && r.AppRole == "user" && r.TenantID == other {
				otherUser = id
			}
		}
		return otherUser != 0
	})
	for _, role := range []uint64{authz.RoleOwner, otherUser} {
		if _, err := s.pol.Grant(t.Context(), nil, authz.GrantArgs{UserID: ana, RoleID: role, Resource: "tenant:5"}); err != nil {
			t.Fatal(err)
		}
	}
	anaThere := features.ServiceArgs{Ctx: t.Context(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: ana, TenantID: other}}
	there := func(command, target string, a any) {
		t.Helper()
		raw, _ := json.Marshal(a)
		if res := s.bus.Execute(bus.Request{ServiceArgs: anaThere, ID: "z-" + command + target, Type: "nexus." + command, Target: target, Args: raw}); res.Common.Code >= 300 {
			t.Fatalf("%s in the second tenant: %s %+v", command, res.Common.Message, res.Problems)
		}
	}
	there("space.create", "zs", map[string]any{"name": "Zed"})
	there("space.addMember", "zs", map[string]any{"user": fmt.Sprint(gil), "role": "viewer"})

	s.ok(ana, "space.create", "gh", map[string]any{"name": "Beta"})
	s.ok(ana, "space.addMember", "gh", map[string]any{"user": fmt.Sprint(gil), "role": "writer"})
	guest := features.Principal{Kind: features.PrincipalUser, UserID: gil, Guest: true}
	until(t, "Gil's channel role", func() bool {
		in := guest
		in.TenantID = 1
		return authz.HasRole(t.Context(), in, "channelGuest", "gh-general")
	})

	// A guest session's subscription with no tenant opens only guest.home
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	args := features.ServiceArgs{Ctx: ctx, Principal: guest}
	if fail := s.subs.Open(subscribe.OpenArgs{ServiceArgs: args, Query: "nexus.channels", Sink: &homeSink{}}); fail == nil || fail.ErrorCode != "not_a_guest" {
		t.Fatalf("a tenant's query with no tenant: %+v", fail)
	}
	sk := &homeSink{}
	if fail := s.subs.Open(subscribe.OpenArgs{ServiceArgs: args, Query: home.Query, Sink: sk}); fail != nil {
		t.Fatalf("guest.home: %s", fail.Message)
	}
	space := func(r home.Result) *home.Space {
		for _, tn := range r.Tenants {
			for i, sp := range tn.Spaces {
				if sp.ID == "gh" {
					return &tn.Spaces[i]
				}
			}
		}
		return nil
	}
	until(t, "both tenants in the guest's home", func() bool {
		r := sk.get()
		sp := space(r)
		if len(r.Tenants) != 2 || sp == nil || sp.Role != "writer" || len(sp.Channels) == 0 {
			return false
		}
		z := r.Tenants[0]
		if z.ID != "5" {
			z = r.Tenants[1]
		}
		return z.Name == "Zenith" && len(z.Spaces) == 1 && z.Spaces[0].ID == "zs" && z.Spaces[0].Role == "viewer"
	})
	before := sk.get().Unread

	// Ana posts in general: the guest's unread count follows
	s.ok(ana, "message.post", "gh-m1", map[string]any{"channel": "gh-general", "text": "welcome"})
	until(t, "the unread count", func() bool { r := sk.get(); return r.Unread == before+1 && space(r).Unread == before+1 })

	// Gil leaves: the tenant drops at once
	mu.Lock()
	delete(tenants, 1)
	mu.Unlock()
	s.ok(ana, "space.removeMember", "gh", map[string]any{"user": fmt.Sprint(gil)})
	until(t, "the tenant gone", func() bool { r := sk.get(); return len(r.Tenants) == 1 && r.Tenants[0].ID == "5" })
	if sk.fail != nil {
		t.Fatalf("guest.home failed: %+v", *sk.fail)
	}
}
