package impl

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/identity/services/tenantservice"
)

// AddGuest (forge 26j-4a) makes a guest who cannot sign in, reuses the user
// of a member elsewhere, refuses a member of the tenant and one guest past
// the cap, and AddMember turns a guest into a member; Members marks guests.
func TestAddGuest(t *testing.T) {
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, identity.Models()...); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&identity.Tenant{Model: db.Model{ID: 1}, Name: "Northwind"}, &identity.Tenant{Model: db.Model{ID: 4}, Name: "Elsewhere"},
		&identity.User{Model: db.Model{ID: 1}, Username: "ana", Email: "ana@example.com", PasswordHash: "x"},
		&identity.User{Model: db.Model{ID: 2}, Username: "lee", Email: "Lee@Example.com", PasswordHash: "x"},
		&identity.Membership{TenantID: 1, UserID: 1}, &identity.Membership{TenantID: 4, UserID: 2},
	} {
		if err := gdb.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := newService(WithDB(gdb), WithMaxGuests(2))
	args := features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 1, TenantID: 1}}
	add := func(email, name string) tenantservice.AddGuestResponse {
		return s.AddGuest(tenantservice.AddGuestArgs{ServiceArgs: args, TenantID: 1, Email: email, Name: name})
	}
	gil := add(" Gil@Example.com ", "Gil Moreau")
	if gil.Common.Code != 200 || gil.UserID == 0 {
		t.Fatalf("adding Gil: %+v", gil.Common)
	}
	var u identity.User
	gdb.First(&u, gil.UserID)
	if u.Username != "gil@example.com" || u.DisplayName != "Gil Moreau" || identity.VerifyPassword(u.PasswordHash, "") {
		t.Errorf("Gil's user: %+v", u)
	}
	if again := add("gil@example.com", ""); again.Common.Code != 200 || again.UserID != gil.UserID {
		t.Errorf("adding Gil again: %+v", again)
	}
	if lee := add("lee@example.com", "Lee"); lee.Common.Code != 200 || lee.UserID != 2 {
		t.Errorf("Lee, a member elsewhere, as a guest: %+v", lee)
	}
	if one := add("max@example.com", "Max"); one.Common.Code != 409 || one.Common.ErrorCode != "too_many_guests" {
		t.Errorf("a third guest past the cap of 2: %+v", one.Common)
	}
	if ana := add("ana@example.com", "Ana"); ana.Common.Code != 409 || ana.Common.ErrorCode != "already_member" {
		t.Errorf("a member as a guest: %+v", ana.Common)
	}
	if bad := add("not an address", "?"); bad.Common.Code != 400 {
		t.Errorf("a bad address: %+v", bad.Common)
	}
	m := s.Members(tenantservice.MembersArgs{ServiceArgs: args, TenantID: 1})
	if m.Common.Code != 200 || len(m.Users) != 3 || !m.Guests[gil.UserID] || !m.Guests[2] || m.Guests[1] {
		t.Errorf("members: %+v %v", m.Common, m.Guests)
	}
	if r := s.AddMember(tenantservice.AddMemberArgs{ServiceArgs: args, TenantID: 1, UserID: 2}); r.Common.Code != 200 {
		t.Fatalf("making Lee a member: %+v", r.Common)
	}
	if m := s.Members(tenantservice.MembersArgs{ServiceArgs: args, TenantID: 1}); m.Guests[2] || !m.Guests[gil.UserID] {
		t.Errorf("after making Lee a member: %v", m.Guests)
	}
}
