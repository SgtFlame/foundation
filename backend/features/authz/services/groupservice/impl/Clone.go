package impl

import (
	"net/http"
	"slices"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"gorm.io/gorm"
)

// cloned is the group a save copies, none when it copies none, and the
// roles to save: the ones it names, or without any all of that group's.
func cloned(tx *gorm.DB, args groupservice.SaveArgs) (authz.TenantGroup, []groupservice.Role, error) {
	var source authz.TenantGroup
	if args.Clone == 0 {
		if args.ClonePeople || slices.ContainsFunc(args.Roles, func(r groupservice.Role) bool { return r.From != 0 }) {
			return source, nil, refuse(http.StatusBadRequest, "invalid_group", "name the group to copy")
		}
		return source, args.Roles, nil
	}
	if args.GroupID != 0 {
		return source, nil, refuse(http.StatusBadRequest, "invalid_group", "only a new group can be a copy of another")
	}
	source, had, err := found(tx, args.TenantID, args.Clone)
	if err != nil {
		return source, nil, err
	}
	if len(args.Roles) == 0 {
		out := make([]groupservice.Role, len(had))
		for i, r := range had {
			out[i] = groupservice.Role{Name: r.Name, From: r.ID}
		}
		return source, out, nil
	}
	seen := map[uint64]bool{0: true}
	for _, r := range had {
		seen[r.ID] = false
	}
	for _, r := range args.Roles {
		if done, ok := seen[r.From]; !ok || done && r.From != 0 {
			return source, nil, refuse(http.StatusNotFound, "group_role_not_found", "copy each role of %s at most once, and no other group's", source.Name)
		}
		seen[r.From] = true
	}
	return source, args.Roles, nil
}

// copyInto gives a new group's roles, by the id of the role each is a copy
// of, what those give, and with ClonePeople the people and agents who hold
// them. An app that is not installed keeps its place, as it does in the
// group copied; a role a group may no longer be given is left out.
func (s *service) copyInto(args groupservice.SaveArgs, tx *gorm.DB, group uint64, copies map[uint64]authz.GroupRole) ([]authz.AccessAudit, error) {
	if len(copies) == 0 {
		return nil, nil
	}
	ids := make([]uint64, 0, len(copies))
	for id := range copies {
		ids = append(ids, id)
	}
	access, err := accessOf(tx, ids...)
	if err != nil {
		return nil, err
	}
	var audits []authz.AccessAudit
	var given []authz.GroupAccess
	for _, a := range access {
		got, err := s.pol().GroupAccessRoles(tx, args.TenantID, []authz.GroupAccess{a})
		if err != nil {
			return nil, err
		}
		gives := a.AppRole
		if len(got) > 0 {
			if !s.offered(got[0], args.TenantID) {
				continue
			}
			gives = got[0].Name
		}
		role := copies[a.GroupRoleID]
		row := authz.GroupAccess{GroupID: group, GroupRoleID: role.ID, AppID: a.AppID, AppRole: a.AppRole, RoleID: a.RoleID}
		if err := tx.Create(&row).Error; err != nil {
			return nil, err
		}
		given = append(given, row)
		audits = append(audits, gave(role.Name, gives, a.AppID))
	}
	if err := s.may(args.ServiceArgs, tx, args.TenantID, given); err != nil {
		return nil, err
	}
	if !args.ClonePeople {
		return audits, nil
	}
	var people []authz.GroupMember
	if err := tx.Where("group_role_id IN ?", ids).Order("id").Find(&people).Error; err != nil {
		return nil, err
	}
	for _, m := range people {
		role := copies[m.GroupRoleID]
		if err := tx.Create(&authz.GroupMember{GroupID: group, UserID: m.UserID, AgentID: m.AgentID, GroupRoleID: role.ID}).Error; err != nil {
			return nil, err
		}
		audits = append(audits, authz.AccessAudit{UserID: m.UserID, AgentID: m.AgentID, Action: "member", Reason: "as " + role.Name})
	}
	return audits, nil
}
