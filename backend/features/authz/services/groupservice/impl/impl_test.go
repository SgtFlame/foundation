package impl

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

const tenant = 5

type fixture struct {
	*testing.T
	pol *authz.Policy
	svc groupservice.Service
}

func setup(t *testing.T) *fixture {
	t.Helper()
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "app.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, authz.Models()...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	authz.Contribute(reg)
	authz.ResourceTypes.Register(reg, authz.ResourceType{Descriptor: extensions.Descriptor{ID: "tenant"}, Parent: "app", Actions: []authz.Action{
		{Name: "read", Class: authz.ClassRead}, {Name: "delete", Class: authz.ClassDelete}, {Name: "manageGroups", Class: authz.ClassAdmin}}})
	authz.ResourceTypes.Register(reg, authz.ResourceType{Descriptor: extensions.Descriptor{ID: "record"}, Parent: "tenant", Fence: "app",
		Actions: []authz.Action{{Name: "read", Class: authz.ClassRead}, {Name: "update", Class: authz.ClassWrite}}})
	authz.ResourceTypes.Register(reg, authz.ResourceType{Descriptor: extensions.Descriptor{ID: "infra"}, Parent: "tenant", Tenant: 1, Actions: []authz.Action{{Name: "read", Class: authz.ClassRead}}})
	authz.ContributedRoles.Register(reg, authz.ContributedRole{Descriptor: extensions.Descriptor{ID: "infra.viewer", Order: 110}, Role: authz.Role{ID: 110, Name: "Infrastructure viewer", Scope: authz.OnTenant, Permissions: []string{"infra.read"}}})
	pol := authz.NewPolicy(gdb, reg)
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })
	f := &fixture{T: t, pol: pol, svc: New(func() Deps {
		return Deps{Policy: pol, Member: func(_ context.Context, tn, u uint64) (bool, error) { return tn == tenant && u < 90, nil }}
	})}
	f.grant(1, authz.RoleOwner)
	f.grant(2, authz.RoleAdmin)
	f.grant(3, authz.RoleEditor)
	f.billing()
	if _, err := pol.SyncAppRoles(t.Context(), tenant, "mail", []authz.AppRole{{ID: "user", Name: "Mail user", Permissions: []string{"app:mail/entity:msg/record.read"}}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) billing() {
	f.Helper()
	read, update := "app:billing/entity:bill/record.read", "app:billing/entity:bill/record.update"
	if _, err := f.pol.SyncAppRoles(f.Context(), tenant, "billing", []authz.AppRole{
		{ID: "manager", Name: "Billing manager", Permissions: []string{read, update}},
		{ID: "viewer", Name: "Billing viewer", Permissions: []string{read}},
		{ID: "one", Name: "One bill", Permissions: []string{read}, ByApp: true},
	}); err != nil {
		f.Fatal(err)
	}
}

func (f *fixture) grant(user, role uint64) {
	f.Helper()
	if _, err := f.pol.Grant(f.Context(), nil, authz.GrantArgs{UserID: user, RoleID: role, Resource: "tenant:5"}); err != nil {
		f.Fatal(err)
	}
}

func as(user uint64) features.ServiceArgs {
	return features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: user, TenantID: tenant}}
}

func (f *fixture) may(user uint64, action, entity string) bool {
	return f.pol.Explain(f.Context(), as(user).Principal, "record."+action, "tenant:5/app:"+entity).Allowed
}

func (f *fixture) ok(c features.ServiceResponse) {
	f.Helper()
	if c.Code >= 300 {
		f.Fatalf("%d %s: %s", c.Code, c.ErrorCode, c.Message)
	}
}

func (f *fixture) refused(c features.ServiceResponse, code string) {
	f.Helper()
	if c.Code < 300 || c.ErrorCode != code {
		f.Fatalf("got %d %s (%s), want %s", c.Code, c.ErrorCode, c.Message, code)
	}
}

// group makes a group with Manager, Member and Reader and gives the role
// ids by name.
func (f *fixture) group(name string) (groupservice.Group, map[string]uint64) {
	f.Helper()
	r := f.svc.Save(groupservice.SaveArgs{ServiceArgs: as(1), TenantID: tenant, Name: name})
	f.ok(r.Common)
	ids := map[string]uint64{}
	for _, x := range r.Group.Roles {
		ids[x.Name] = x.ID
	}
	return r.Group, ids
}

func (f *fixture) put(by, group, user, role uint64) features.ServiceResponse {
	return f.svc.SetMembers(groupservice.SetMembersArgs{ServiceArgs: as(by), TenantID: tenant, GroupID: group, Members: []groupservice.Member{{UserID: user, RoleID: role}}}).Common
}

func (f *fixture) gives(by, group uint64, a ...groupservice.Access) features.ServiceResponse {
	return f.svc.SetAccess(groupservice.SetAccessArgs{ServiceArgs: as(by), TenantID: tenant, GroupID: group, Access: a}).Common
}

// A CFO who manages Finance and is a member of CLevel, and a CEO who only
// reads Finance: access adds up, follows each change at once, and says
// which group gives it.
func TestGroupsGiveRoles(t *testing.T) {
	f := setup(t)
	const cfo, ceo = 11, 12
	finance, fr := f.group("Finance")
	clevel, cr := f.group("CLevel")
	f.ok(f.gives(1, finance.ID,
		groupservice.Access{RoleID: fr["Manager"], App: "billing", AppRole: "manager"},
		groupservice.Access{RoleID: fr["Reader"], App: "billing", AppRole: "viewer"}))
	f.ok(f.gives(1, clevel.ID, groupservice.Access{RoleID: cr["Member"], App: "mail", AppRole: "user"}))
	f.ok(f.put(1, finance.ID, cfo, fr["Manager"]))
	f.ok(f.put(1, finance.ID, ceo, fr["Reader"]))
	f.ok(f.put(1, clevel.ID, cfo, cr["Member"]))

	if !f.may(cfo, "update", "billing/entity:bill") || !f.may(cfo, "read", "mail/entity:msg") {
		t.Error("the CFO does not hold what both groups give")
	}
	if !f.may(ceo, "read", "billing/entity:bill") || f.may(ceo, "update", "billing/entity:bill") || f.may(ceo, "read", "mail/entity:msg") {
		t.Error("the CEO holds other than Finance's Reader gives")
	}
	if d := f.pol.Explain(f.Context(), as(ceo).Principal, "record.read", "tenant:5/app:billing/entity:bill"); !strings.Contains(d.Reason, "the group Finance (as Reader)") {
		t.Errorf("the reason is %q", d.Reason)
	}
	elsewhere := as(cfo).Principal
	elsewhere.TenantID = 6
	if f.pol.Explain(f.Context(), elsewhere, "record.read", "tenant:6/app:billing/entity:bill").Allowed {
		t.Error("a group reaches another tenant")
	}

	p := f.svc.Person(groupservice.PersonArgs{ServiceArgs: as(1), TenantID: tenant, UserID: cfo})
	f.ok(p.Common)
	if len(p.Groups) != 2 || p.Groups[1].Role != "Manager" || len(p.Holds) != 2 || p.Holds[0].Name != "Billing manager" || p.Holds[0].Group != "Finance" {
		t.Errorf("the CFO: %+v", p)
	}

	// a role in the group changes what it gives at once, and a direct grant
	// adds to it
	f.ok(f.put(1, finance.ID, cfo, fr["Member"]))
	if f.may(cfo, "read", "billing/entity:bill") {
		t.Error("Finance's Member gives billing")
	}
	roles, err := f.pol.Roles()
	if err != nil {
		t.Fatal(err)
	}
	for id, r := range roles {
		if r.AppRole == "manager" {
			f.grant(ceo, id)
		}
	}
	if !f.may(ceo, "update", "billing/entity:bill") {
		t.Error("the CEO's own role does not add to the group's")
	}

	// an uninstall takes the access away, the grid stays, and installing
	// again gives it back
	f.ok(f.put(1, finance.ID, cfo, fr["Manager"]))
	if err := f.pol.RemoveAppRoles(f.Context(), tenant, "billing"); err != nil {
		t.Fatal(err)
	}
	if f.may(cfo, "read", "billing/entity:bill") {
		t.Error("a role of an app that is gone still holds")
	}
	f.billing()
	if !f.may(cfo, "update", "billing/entity:bill") {
		t.Error("installing again did not give the group's access back")
	}

	// leaving the tenant leaves its groups
	if err := f.pol.RevokeUnder(f.Context(), nil, cfo, "tenant:5", 1); err != nil {
		t.Fatal(err)
	}
	if m := f.svc.Members(groupservice.MembersArgs{ServiceArgs: as(1), TenantID: tenant, GroupID: finance.ID}); len(m.Members) != 1 || f.may(cfo, "read", "mail/entity:msg") {
		t.Errorf("who left is still in: %+v", m.Members)
	}
	f.ok(f.svc.Delete(groupservice.DeleteArgs{ServiceArgs: as(1), TenantID: tenant, GroupID: clevel.ID}).Common)
	if l := f.svc.List(groupservice.ListArgs{ServiceArgs: as(1), TenantID: tenant}); len(l.Groups) != 1 || l.Groups[0].Name != "Finance" || len(l.Groups[0].Access) != 2 {
		t.Errorf("the groups: %+v", l.Groups)
	}
}

// Nobody gives through a group what they may not give themselves.
func TestGroupsDoNotEscalate(t *testing.T) {
	f := setup(t)
	g, r := f.group("Owners")
	owner := groupservice.Access{RoleID: r["Manager"], TenantRoleID: authz.RoleOwner}

	f.refused(f.put(3, g.ID, 3, r["Member"]), "access_denied") // an Editor manages no groups
	f.refused(f.gives(2, g.ID, owner), "access_denied")        // an Administrator is no Owner
	f.ok(f.gives(1, g.ID, owner))
	f.refused(f.put(2, g.ID, 2, r["Manager"]), "access_denied")
	if f.pol.Explain(f.Context(), as(2).Principal, "tenant.delete", "tenant:5").Allowed {
		t.Error("the Administrator became an Owner")
	}
	f.ok(f.put(2, g.ID, 2, r["Member"])) // which gives nothing
	f.ok(f.put(1, g.ID, 20, r["Manager"]))
	f.refused(f.put(2, g.ID, 20, 0), "access_denied") // nor taken away
	f.refused(f.svc.Delete(groupservice.DeleteArgs{ServiceArgs: as(2), TenantID: tenant, GroupID: g.ID}).Common, "access_denied")
	f.refused(f.svc.Save(groupservice.SaveArgs{ServiceArgs: as(2), TenantID: tenant, GroupID: g.ID, Name: "Owners", Roles: g.Roles, Join: "Manager", Revision: g.Revision}).Common, "access_denied")

	f.refused(f.gives(1, g.ID, groupservice.Access{RoleID: r["Manager"], TenantRoleID: authz.RoleSuperAdmin}), "role_not_found")
	f.refused(f.gives(1, g.ID, groupservice.Access{RoleID: r["Manager"], App: "billing", AppRole: "one"}), "role_not_found")
	f.refused(f.gives(1, g.ID, groupservice.Access{RoleID: r["Manager"], App: "nowhere", AppRole: "x"}), "role_not_found")
	f.refused(f.put(1, g.ID, 95, r["Member"]), "not_member")
	f.refused(f.svc.List(groupservice.ListArgs{ServiceArgs: as(1), TenantID: 6}).Common, "access_denied")

	c := f.svc.Choices(groupservice.ChoicesArgs{ServiceArgs: as(1), TenantID: tenant})
	f.ok(c.Common)
	if slices.ContainsFunc(c.Choices, func(x groupservice.Choice) bool {
		return x.AppRole == "one" || x.TenantRoleID == authz.RoleSuperAdmin || x.TenantRoleID == 110
	}) {
		t.Errorf("the choices: %+v", c.Choices)
	}
}

// Saving keeps roles by id, refuses a stale or ambiguous save, and a
// group may take every new member.
func TestGroupsSaveAndJoin(t *testing.T) {
	f := setup(t)
	g, r := f.group("Employees")
	save := func(a groupservice.SaveArgs) groupservice.SaveResponse {
		a.ServiceArgs, a.TenantID = as(1), tenant
		return f.svc.Save(a)
	}
	f.refused(save(groupservice.SaveArgs{Name: " employees "}).Common, "group_exists")
	f.ok(f.put(1, g.ID, 20, r["Member"]))
	f.refused(save(groupservice.SaveArgs{GroupID: g.ID, Name: "Staff", Revision: g.Revision, Roles: []groupservice.Role{{ID: r["Reader"], Name: "Reader"}}}).Common, "group_role_in_use")
	s := save(groupservice.SaveArgs{GroupID: g.ID, Name: "Staff", Revision: g.Revision, Join: "Person", Roles: []groupservice.Role{{ID: r["Member"], Name: "Person"}, {Name: "Lead"}}})
	f.ok(s.Common)
	if len(s.Group.Roles) != 2 || s.Group.Roles[0].ID != r["Member"] || s.Group.Roles[0].People != 1 || s.Group.JoinRoleID != r["Member"] {
		t.Errorf("saved: %+v", s.Group)
	}
	f.refused(save(groupservice.SaveArgs{GroupID: g.ID, Name: "Late", Revision: g.Revision, Roles: s.Group.Roles}).Common, "stale_revision")
	f.ok(f.gives(1, g.ID, groupservice.Access{RoleID: r["Member"], App: "mail", AppRole: "user"}))
	if err := f.pol.JoinGroups(f.Context(), f.pol.DB(), tenant, 30, 1); err != nil {
		t.Fatal(err)
	}
	f.pol.Changed()
	if !f.may(30, "read", "mail/entity:msg") {
		t.Error("a new member did not join")
	}
}

// A new group may be a copy of another: its roles, what they give and, if
// asked, its people, refused whole when that would escalate; the two are
// apart afterwards.
func TestGroupsClone(t *testing.T) {
	f := setup(t)
	finance, r := f.group("Finance")
	f.ok(f.gives(1, finance.ID,
		groupservice.Access{RoleID: r["Manager"], App: "billing", AppRole: "manager"},
		groupservice.Access{RoleID: r["Reader"], App: "billing", AppRole: "viewer"},
		groupservice.Access{RoleID: r["Member"], App: "mail", AppRole: "user"}))
	f.ok(f.put(1, finance.ID, 11, r["Manager"]))
	f.ok(f.put(1, finance.ID, 12, r["Reader"]))
	if err := f.pol.RemoveAppRoles(f.Context(), tenant, "mail"); err != nil {
		t.Fatal(err)
	}
	save := func(by uint64, a groupservice.SaveArgs) groupservice.SaveResponse {
		a.ServiceArgs, a.TenantID = as(by), tenant
		return f.svc.Save(a)
	}
	people := func(g uint64) []groupservice.Member {
		return f.svc.Members(groupservice.MembersArgs{ServiceArgs: as(1), TenantID: tenant, GroupID: g}).Members
	}

	// all of it, without its people; the app that is not installed too
	c := save(1, groupservice.SaveArgs{Name: "Accounts", Clone: finance.ID})
	f.ok(c.Common)
	if len(c.Group.Roles) != 3 || len(c.Group.Access) != 3 || c.Group.JoinRoleID != 0 || len(people(c.Group.ID)) != 0 {
		t.Fatalf("the copy: %+v", c.Group)
	}
	for _, x := range c.Group.Roles {
		if x.ID == r[x.Name] || x.ID == 0 {
			t.Errorf("%s is the source's own role", x.Name)
		}
	}
	f.ok(f.put(1, c.Group.ID, 20, c.Group.Roles[0].ID))
	if !f.may(20, "update", "billing/entity:bill") {
		t.Error("the copy's Manager does not give what Finance's gives")
	}

	// some of its roles, one under another name, with the people who hold them
	c = save(1, groupservice.SaveArgs{Name: "Payables", Clone: finance.ID, ClonePeople: true, Roles: []groupservice.Role{{Name: "Auditor", From: r["Reader"]}, {Name: "Temp"}}})
	f.ok(c.Common)
	if m := people(c.Group.ID); len(m) != 1 || m[0].UserID != 12 || m[0].RoleID != c.Group.Roles[0].ID || len(c.Group.Access) != 1 {
		t.Errorf("Payables: %+v %+v", c.Group, m)
	}

	// changing the copy leaves the source alone
	f.ok(f.gives(1, c.Group.ID, groupservice.Access{RoleID: c.Group.Roles[0].ID, App: "billing"}))
	if !f.may(12, "read", "billing/entity:bill") || len(people(finance.ID)) != 2 {
		t.Error("changing the copy changed Finance")
	}

	other, or := f.group("Owners")
	f.ok(f.gives(1, other.ID, groupservice.Access{RoleID: or["Manager"], TenantRoleID: authz.RoleOwner}))
	f.refused(save(2, groupservice.SaveArgs{Name: "Mine", Clone: other.ID}).Common, "access_denied") // an Administrator is no Owner
	f.ok(save(2, groupservice.SaveArgs{Name: "Mine", Clone: other.ID, Roles: []groupservice.Role{{Name: "Member", From: or["Member"]}}}).Common)
	before := len(f.svc.List(groupservice.ListArgs{ServiceArgs: as(1), TenantID: tenant}).Groups)
	f.refused(save(1, groupservice.SaveArgs{Name: "X", Clone: 999}).Common, "group_not_found")
	f.refused(save(1, groupservice.SaveArgs{Name: "X", Clone: finance.ID, Roles: []groupservice.Role{{Name: "A", From: or["Manager"]}}}).Common, "group_role_not_found")
	f.refused(save(1, groupservice.SaveArgs{Name: "X", Clone: finance.ID, Roles: []groupservice.Role{{Name: "A", From: r["Reader"]}, {Name: "B", From: r["Reader"]}}}).Common, "group_role_not_found")
	f.refused(save(1, groupservice.SaveArgs{Name: "X", Roles: []groupservice.Role{{Name: "A", From: r["Reader"]}}}).Common, "invalid_group")
	f.refused(save(1, groupservice.SaveArgs{GroupID: other.ID, Revision: other.Revision, Name: "Owners", Clone: finance.ID}).Common, "invalid_group")
	if n := len(f.svc.List(groupservice.ListArgs{ServiceArgs: as(1), TenantID: tenant}).Groups); n != before {
		t.Errorf("a refused copy left %d groups, not %d", n, before)
	}
}

// Who holds a tenant's roles counts those who hold one through a group,
// and names the group; a direct grant and a record's grants do not.
func TestHoldersThroughGroups(t *testing.T) {
	f := setup(t)
	const cfo = 11
	finance, fr := f.group("Finance")
	f.ok(f.gives(1, finance.ID, groupservice.Access{RoleID: fr["Manager"], TenantRoleID: authz.RoleOwner}))
	f.ok(f.put(1, finance.ID, cfo, fr["Manager"]))
	if o := authz.Owners(tenant); !slices.Equal(o, []uint64{1, cfo}) {
		t.Errorf("the owners are %v", o)
	}
	on, err := f.pol.GroupGrantsOn("tenant:5")
	if err != nil || len(on) != 1 || on[0].UserID != cfo || on[0].Group != "Finance" || on[0].GroupRole != "Manager" || on[0].ID != 0 {
		t.Errorf("groups give %+v (%v)", on, err)
	}
	if on, err := f.pol.GroupGrantsOn("tenant:5/app:billing"); err != nil || len(on) != 0 {
		t.Errorf("groups give %+v on an app (%v)", on, err)
	}
	i := slices.IndexFunc(authz.TenantRoleChoices(t.Context(), tenant), func(c authz.RoleChoice) bool { return c.Name == "Owner" })
	if i < 0 || authz.TenantRoleChoices(t.Context(), tenant)[i].People != 2 {
		t.Error("the role's count leaves out who holds it through a group")
	}
}
