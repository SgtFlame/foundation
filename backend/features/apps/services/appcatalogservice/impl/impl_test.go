package impl

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/apps/catalog"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/services/appcatalogservice"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
)

// fakeStore holds the tenants' installs only.
type fakeStore map[uint64]map[string]apps.Install

func (f fakeStore) Get(context.Context, uint64, string, string) (live.Projected, bool, error) {
	return live.Projected{}, false, nil
}

func (f fakeStore) Watch(_ context.Context, tenant uint64, projector, _ string) (<-chan *live.Entry, error) {
	out := make(chan *live.Entry, len(f[tenant])+1)
	if projector == installs.Projector {
		for id, in := range f[tenant] {
			raw, _ := json.Marshal(in)
			out <- &live.Entry{Key: installs.TargetType + "." + id, Value: live.Projected{Value: raw}}
		}
	}
	out <- nil
	return out, nil
}

func (f fakeStore) WaitFor(context.Context, uint64, string, string, uint64, time.Duration) (live.Projected, error) {
	return live.Projected{}, nil
}

func (f fakeStore) Follow(context.Context, uint64, live.Area, string, string, []string, func(live.Event) error) error {
	return nil
}

// TestOffers: an app is offered to no tenant until a Super Administrator
// offers it, to all or to some; a tenant's administrator sees only what is
// offered to theirs (forge 88a).
func TestOffers(t *testing.T) {
	ctx := context.Background()
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, slices.Concat(authz.Models(), catalog.Models())...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	authz.Contribute(reg)
	apps.ContributeAccess(reg)
	catalog.ContributeAccess(reg)
	for _, p := range []catalog.Package{
		{Descriptor: extensions.Descriptor{ID: "lib"}, Title: "Lib", Kind: catalog.KindLibrary},
		{Descriptor: extensions.Descriptor{ID: "mail"}, Title: "Mail", Kind: catalog.KindApp, Requires: []string{"lib"}},
		{Descriptor: extensions.Descriptor{ID: "suite"}, Title: "Suite", Kind: catalog.KindBundle, Requires: []string{"mail"}},
	} {
		catalog.Packages.Register(reg, p)
	}
	pol := authz.NewPolicy(gdb, reg)
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })
	grant := func(user, role uint64, res string) {
		if _, err := pol.Grant(ctx, nil, authz.GrantArgs{UserID: user, RoleID: role, Resource: res}); err != nil {
			t.Fatal(err)
		}
	}
	grant(1, authz.RoleSuperAdmin, "app")
	grant(2, authz.RoleAdmin, "tenant:10")
	grant(3, authz.RoleViewer, "tenant:10")
	as := func(user, tenant uint64) features.ServiceArgs {
		return features.ServiceArgs{Ctx: ctx, Principal: features.Principal{Kind: features.PrincipalUser, UserID: user, TenantID: tenant}}
	}
	mail := apps.Install{App: "mail", Status: apps.InstallInstalled, Version: apps.Version{Version: 1}}
	store := fakeStore{12: {"mail": mail}}
	deps := Deps{Projections: store, Registry: reg, Policy: pol, Tenant: func(_ context.Context, id uint64) (bool, error) { return id >= 10 && id < 20, nil }}
	s := New(WithDB(gdb), WithDeps(func() Deps { return deps }))
	set := func(user uint64, app, audience string, tenants ...uint64) uint16 {
		return uint16(s.SetOffer(appcatalogservice.SetOfferArgs{ServiceArgs: as(user, 10), App: app, Audience: audience, Tenants: tenants}).Common.Code)
	}
	offered := func(app string, tenant uint64) bool {
		return s.Offered(appcatalogservice.OfferedArgs{ServiceArgs: features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(tenant)}, App: app, TenantID: tenant}).Offered
	}
	state := func(user, tenant uint64, app string) string {
		r := s.List(appcatalogservice.ListArgs{ServiceArgs: as(user, tenant), TenantID: tenant})
		if r.Common.Code >= 300 {
			return r.Common.ErrorCode
		}
		for _, i := range r.Apps {
			if i.App == app {
				return i.State
			}
		}
		return ""
	}

	if offered("mail", 10) || state(1, 10, "mail") != appcatalogservice.StateNotOffered || state(2, 10, "mail") != "" {
		t.Fatal("mail is offered before anybody offered it")
	}
	if set(2, "mail", catalog.OfferAll) != authz.Status {
		t.Fatal("a tenant's administrator offered an app")
	}
	if set(1, "lib", catalog.OfferAll) != 404 || set(1, "mail", "some") != 400 || set(1, "mail", catalog.OfferSelected, 99) != 404 {
		t.Fatal("a bad offer was taken")
	}
	if set(1, "mail", catalog.OfferSelected, 10) >= 300 || !offered("mail", 10) || offered("mail", 11) || state(2, 10, "mail") != appcatalogservice.StateAvailable {
		t.Fatal("mail is not offered to tenant 10 alone")
	}
	if set(1, "mail", catalog.OfferAll) >= 300 || !offered("mail", 11) {
		t.Fatal("mail is not offered to all")
	}
	if r := s.OfferTenant(appcatalogservice.OfferTenantArgs{ServiceArgs: as(1, 10), App: "mail", TenantID: 10}); r.Common.Code != 409 {
		t.Fatalf("withdrew from one an app offered to all: %+v", r)
	}
	if set(1, "mail", catalog.OfferNone) >= 300 || offered("mail", 10) {
		t.Fatal("mail is still offered")
	}
	// A bundle's offer is its apps'
	if set(1, "suite", catalog.OfferSelected, 10) >= 300 || !offered("mail", 10) || offered("mail", 11) {
		t.Fatal("the bundle does not offer mail")
	}
	set(1, "suite", catalog.OfferNone)

	// Only who may install apps in the tenant lists or installs there
	for _, who := range [][2]uint64{{3, 10}, {2, 11}} {
		if r := s.List(appcatalogservice.ListArgs{ServiceArgs: as(who[0], 10), TenantID: who[1]}); r.Common.Code != authz.Status {
			t.Errorf("user %d listed the apps of tenant %d", who[0], who[1])
		}
		if r := s.Install(appcatalogservice.InstallArgs{ServiceArgs: as(who[0], 10), App: "mail", TenantID: who[1]}); r.Common.Code != authz.Status {
			t.Errorf("user %d installed in tenant %d", who[0], who[1])
		}
	}
	if r := s.Install(appcatalogservice.InstallArgs{ServiceArgs: as(2, 10), App: "mail", TenantID: 10}); r.Common.Code != 403 {
		t.Errorf("installed an app not offered: %+v", r)
	}
	if r := s.Seeded(appcatalogservice.SeededArgs{ServiceArgs: as(1, 10), TenantID: 10, Apps: []string{"mail"}, Offer: true}); r.Common.Code != 403 {
		t.Errorf("a person recorded a seeding: %+v", r)
	}

	// The upgrade offers a tenant what it has, once
	if err := OfferInstalled(ctx, gdb, deps, []uint64{10, 12}); err != nil {
		t.Fatal(err)
	}
	if !offered("mail", 12) || offered("mail", 10) {
		t.Fatal("the upgrade did not offer what is installed")
	}
	set(1, "mail", catalog.OfferNone)
	if err := OfferInstalled(ctx, gdb, deps, []uint64{12}); err != nil || offered("mail", 12) {
		t.Fatal("a later start offered it again", err)
	}
}
