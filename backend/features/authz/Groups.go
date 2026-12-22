package authz

import (
	"cmp"
	"context"
	"slices"

	"github.com/SgtFlame/foundation/backend/features/db"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Groups (forge 88c, RBAC.md › Groups): a tenant's groups each have a few
// roles of their own (Manager, Member, Reader), each person or agent in a
// group holds one of them, and the group's access maps each of its roles
// to at most one role per app and one tenant role. What a group gives is
// worked out as grants on the tenant whenever a principal's grants are
// read (dbSource.Grants), so every check, row rule and effective
// permission sees them as it does a grant made to the person. Access adds
// up: no group takes away what another gives.

// TenantGroup is a group of a tenant.
type TenantGroup struct {
	db.Model
	TenantID    uint64 `gorm:"index;not null"`
	Name        string `gorm:"not null"`
	Description string
	// JoinRoleID is the group role every new member of the tenant is given;
	// 0 adds nobody.
	JoinRoleID uint64
	Revision   int
}

// GroupRole is one of a group's own roles.
type GroupRole struct {
	db.Model
	GroupID  uint64 `gorm:"index;not null"`
	Name     string `gorm:"not null"`
	Position int
}

// GroupMember is a person or an agent (UserID is then 0) in a group, with
// their one role there.
type GroupMember struct {
	db.Model
	GroupID     uint64 `gorm:"uniqueIndex:group_member;not null"`
	UserID      uint64 `gorm:"uniqueIndex:group_member;index"`
	AgentID     uint64 `gorm:"uniqueIndex:group_member;index"`
	GroupRoleID uint64 `gorm:"index;not null"`
}

// GroupAccess is what a group role gives: a role of an app, by the app's
// and its manifest's ids so it outlives an uninstall, or, with AppID
// empty, the tenant role RoleID.
type GroupAccess struct {
	db.Model
	GroupID     uint64 `gorm:"index;not null"`
	GroupRoleID uint64 `gorm:"uniqueIndex:group_access;not null"`
	AppID       string `gorm:"uniqueIndex:group_access"`
	AppRole     string
	RoleID      uint64
}

// groupGrants is what a principal's groups give them now, as grants on the
// groups' tenants. Access to an app that is not installed gives nothing.
func groupGrants(tx *gorm.DB, agent bool, id uint64) ([]RoleGrant, error) {
	if id == 0 {
		return nil, nil
	}
	q := tx.Where("user_id = ? AND agent_id = 0", id)
	if agent {
		q = tx.Where("agent_id = ?", id)
	}
	var in []GroupMember
	if err := q.Order("id").Find(&in).Error; err != nil || len(in) == 0 {
		return nil, err
	}
	return givenTo(tx, in)
}

// givenTo is the groups some members are in, as grants of no role, then
// what the groups give them, as grants.
func givenTo(tx *gorm.DB, in []GroupMember) ([]RoleGrant, error) {
	groups, roles := []uint64{}, []uint64{}
	for _, m := range in {
		groups, roles = append(groups, m.GroupID), append(roles, m.GroupRoleID)
	}
	var gs []TenantGroup
	if err := tx.Where("id IN ?", groups).Find(&gs).Error; err != nil {
		return nil, err
	}
	var rs []GroupRole
	if err := tx.Where("id IN ?", roles).Find(&rs).Error; err != nil {
		return nil, err
	}
	var access []GroupAccess
	if err := tx.Where("group_role_id IN ?", roles).Order("id").Find(&access).Error; err != nil {
		return nil, err
	}
	var out []RoleGrant
	for _, m := range in {
		gi := slices.IndexFunc(gs, func(g TenantGroup) bool { return g.ID == m.GroupID })
		ri := slices.IndexFunc(rs, func(r GroupRole) bool { return r.ID == m.GroupRoleID })
		if gi >= 0 && ri >= 0 {
			out = append(out, RoleGrant{UserID: m.UserID, AgentID: m.AgentID, Resource: Resource("tenant", gs[gi].TenantID), GroupID: m.GroupID, GroupRoleID: m.GroupRoleID, Group: gs[gi].Name, GroupRole: rs[ri].Name})
		}
	}
	for _, a := range access {
		gi := slices.IndexFunc(gs, func(g TenantGroup) bool { return g.ID == a.GroupID })
		ri := slices.IndexFunc(rs, func(r GroupRole) bool { return r.ID == a.GroupRoleID })
		if gi < 0 || ri < 0 {
			continue
		}
		role, err := roleOfAccess(tx, gs[gi].TenantID, a)
		if err != nil {
			return nil, err
		}
		if role == 0 {
			continue
		}
		for _, m := range in {
			if m.GroupRoleID != a.GroupRoleID {
				continue
			}
			g := RoleGrant{UserID: m.UserID, AgentID: m.AgentID, RoleID: role, Resource: Resource("tenant", gs[gi].TenantID), GroupID: a.GroupID, GroupRoleID: a.GroupRoleID, Group: gs[gi].Name, GroupRole: rs[ri].Name}
			g.CreatedAt = a.CreatedAt
			if m.CreatedAt.After(g.CreatedAt) {
				g.CreatedAt = m.CreatedAt
			}
			out = append(out, g)
		}
	}
	return out, nil
}

// HoldersOn is who holds roles on a tenant: the grants on it, then what
// its groups give their members. Ask it, not GrantsOn, for the holders of
// a tenant's roles.
func (pol *Policy) HoldersOn(tx *gorm.DB, tenant uint64) ([]RoleGrant, error) {
	if tx == nil {
		tx = pol.db
	}
	out, err := pol.GrantsOn(tx, Resource("tenant", tenant), false)
	if err != nil {
		return nil, err
	}
	groups, err := pol.groupGrantsOn(tx, tenant)
	return append(out, groups...), err
}

// groupGrantsOn is what a tenant's groups give all their members.
func (pol *Policy) groupGrantsOn(tx *gorm.DB, tenant uint64) ([]RoleGrant, error) {
	var in []GroupMember
	err := tx.Where("group_id IN (?)", tx.Model(&TenantGroup{}).Select("id").Where("tenant_id = ?", tenant)).Order("id").Find(&in).Error
	if err != nil || len(in) == 0 {
		return nil, err
	}
	all, err := givenTo(tx, in)
	return slices.DeleteFunc(all, func(g RoleGrant) bool { return g.RoleID == 0 }), err
}

// GroupGrantsOn is what groups give on resource: something only when it
// is a tenant, where groups give their roles.
func (pol *Policy) GroupGrantsOn(resource string) ([]RoleGrant, error) {
	resource = Normalize(resource)
	t := tenantOf(resource)
	if t == 0 || resource != Resource("tenant", t) {
		return nil, nil
	}
	return pol.groupGrantsOn(pol.db, t)
}

// roleOfAccess is the id of the role access gives, 0 while its app is not
// installed.
func roleOfAccess(tx *gorm.DB, tenant uint64, a GroupAccess) (uint64, error) {
	if a.AppID == "" {
		return a.RoleID, nil
	}
	var ids []uint64
	err := tx.Model(&CustomRole{}).Where("tenant_id = ? AND app_id = ? AND app_role = ?", tenant, a.AppID, a.AppRole).Limit(1).Pluck("id", &ids).Error
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	return ids[0], nil
}

// GroupAccessRoles is the roles group access gives in a tenant, without
// those of apps that are not installed.
func (pol *Policy) GroupAccessRoles(tx *gorm.DB, tenant uint64, access []GroupAccess) ([]Role, error) {
	if tx == nil {
		tx = pol.db
	}
	roles, err := pol.Roles()
	if err != nil {
		return nil, err
	}
	var out []Role
	for _, a := range access {
		id, err := roleOfAccess(tx, tenant, a)
		if err != nil {
			return nil, err
		}
		if r, ok := roles[id]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// GroupMay tells whether a group of the tenant may give role: a role of
// one of its apps, a custom role of its own or a built-in tenant role, not
// one held on the application, pinned to another tenant, given only by a
// Super Administrator, or whose every permission is held only in another
// tenant (the root tenant's infrastructure roles).
func (pol *Policy) GroupMay(role Role, tenant uint64) bool {
	if role.Scope != OnTenant || role.SuperOnly || !GrantableOn(role, Resource("tenant", tenant)) {
		return false
	}
	return pol.heldIn(role, tenant)
}

// heldIn tells whether a tenant role gives anything in the tenant: false
// when its every permission is held only in another one.
func (pol *Policy) heldIn(role Role, tenant uint64) bool {
	for _, perm := range role.Permissions {
		if _, plain, ok := ScopedPermission(perm); ok {
			perm = plain
		}
		if typ, _, ok := actionOf(pol.registry, perm); !ok || typ.Tenant == 0 || typ.Tenant == tenant {
			return true
		}
	}
	return len(role.Permissions) == 0
}

// Named tells whether a permission is held only through roles that name it
// (Action.Named).
func (pol *Policy) Named(perm string) bool {
	_, act, ok := actionOf(pol.registry, perm)
	return ok && act.Named
}

// onlyNamed tells whether every permission of a role is a Named one (forge
// 68x-1: Space moderator), so holding it on the tenant says nothing of who
// someone is there and an audience does not name it.
func (pol *Policy) onlyNamed(role Role) bool {
	for _, perm := range role.Permissions {
		if _, act, ok := actionOf(pol.registry, perm); !ok || !act.Named {
			return false
		}
	}
	return len(role.Permissions) > 0
}

// JoinGroups adds a new member of a tenant to the groups that take every
// new member, inside tx; the caller calls Changed once it commits.
func (pol *Policy) JoinGroups(ctx context.Context, tx *gorm.DB, tenant, user, by uint64) error {
	var groups []TenantGroup
	if err := tx.Where("tenant_id = ? AND join_role_id <> 0", tenant).Order("id").Find(&groups).Error; err != nil {
		return err
	}
	for _, g := range groups {
		m := GroupMember{GroupID: g.ID, UserID: user, GroupRoleID: g.JoinRoleID}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&m)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			pol.auditIn(ctx, tx, AccessAudit{Kind: AuditGroup, UserID: user, ActorID: by, TenantID: tenant, Action: "joined", Resource: GroupResource(tenant, g.ID), Reason: g.Name + " takes every new member"})
		}
	}
	return nil
}

// GroupResource is the path a change of a group is audited on.
func GroupResource(tenant, group uint64) string {
	return Resource("tenant", tenant) + "/" + Resource("group", group)
}

// leaveGroups takes a user out of a tenant's groups, or with user 0
// deletes the tenant's groups, inside tx. It tells whether any were.
func (pol *Policy) leaveGroups(ctx context.Context, tx *gorm.DB, tenant, user, by uint64) (bool, error) {
	var groups []TenantGroup
	if err := tx.Where("tenant_id = ?", tenant).Find(&groups).Error; err != nil || len(groups) == 0 {
		return false, err
	}
	did := false
	for _, g := range groups {
		if user == 0 {
			if err := DeleteGroup(tx, g.ID); err != nil {
				return did, err
			}
			did = true
			continue
		}
		res := tx.Where("group_id = ? AND user_id = ? AND agent_id = 0", g.ID, user).Delete(&GroupMember{})
		if res.Error != nil {
			return did, res.Error
		}
		if res.RowsAffected > 0 {
			did = true
			pol.auditIn(ctx, tx, AccessAudit{Kind: AuditGroup, UserID: user, ActorID: by, TenantID: tenant, Action: "left", Resource: GroupResource(tenant, g.ID), Reason: "left the tenant"})
		}
	}
	return did, nil
}

// DeleteGroup deletes a group with its roles, members and access, inside
// tx.
func DeleteGroup(tx *gorm.DB, group uint64) error {
	for _, m := range []any{&GroupMember{}, &GroupAccess{}, &GroupRole{}} {
		if err := tx.Where("group_id = ?", group).Delete(m).Error; err != nil {
			return err
		}
	}
	return tx.Delete(&TenantGroup{}, group).Error
}

// ForgetRole removes a deleted custom role from every group's access,
// inside tx.
func ForgetRole(tx *gorm.DB, role uint64) error {
	return tx.Where("app_id = '' AND role_id = ?", role).Delete(&GroupAccess{}).Error
}

// SortGroupRoles puts a group's roles in their order.
func SortGroupRoles(roles []GroupRole) {
	slices.SortFunc(roles, func(a, b GroupRole) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), cmp.Compare(a.ID, b.ID))
	})
}
