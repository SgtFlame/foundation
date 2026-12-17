package impl

import (
	"net/http"
	"slices"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"gorm.io/gorm"
)

func (s *service) Members(args groupservice.MembersArgs) groupservice.MembersResponse {
	if f := s.open(args.ServiceArgs, args.TenantID); f != nil {
		return groupservice.MembersResponse{Common: *f}
	}
	tx := s.db(args.Context())
	if _, _, err := found(tx, args.TenantID, args.GroupID); err != nil {
		return groupservice.MembersResponse{Common: *answer(args.ServiceArgs, err)}
	}
	var rows []authz.GroupMember
	if err := tx.Where("group_id = ?", args.GroupID).Order("id").Find(&rows).Error; err != nil {
		return groupservice.MembersResponse{Common: *internal(args.ServiceArgs, err)}
	}
	out := make([]groupservice.Member, len(rows))
	for i, r := range rows {
		out[i] = groupservice.Member{UserID: r.UserID, AgentID: r.AgentID, RoleID: r.GroupRoleID}
		if r.AgentID != 0 {
			if a, ok, err := authz.FindAgent(args.Context(), args.TenantID, r.AgentID); err == nil && ok {
				out[i].Name = a.Name
			}
		}
	}
	return groupservice.MembersResponse{Common: features.OK(), Members: out}
}

// belongs refuses someone who is not a member, or an agent, of the tenant.
func (s *service) belongs(args features.ServiceArgs, tenant uint64, m groupservice.Member) error {
	if (m.UserID == 0) == (m.AgentID == 0) {
		return refuse(http.StatusBadRequest, "invalid_group", "name a person or an agent")
	}
	if m.AgentID != 0 {
		_, ok, err := authz.FindAgent(args.Context(), tenant, m.AgentID)
		if err == nil && !ok {
			err = refuse(http.StatusBadRequest, "not_member", "only the tenant's agents can be in its groups")
		}
		return err
	}
	if ask := s.deps().Member; ask != nil {
		ok, err := ask(args.Context(), tenant, m.UserID)
		if err == nil && !ok {
			err = refuse(http.StatusBadRequest, "not_member", "only members of the tenant can be in its groups")
		}
		return err
	}
	return nil
}

func (s *service) SetMembers(args groupservice.SetMembersArgs) groupservice.SetMembersResponse {
	if f := s.open(args.ServiceArgs, args.TenantID); f != nil {
		return groupservice.SetMembersResponse{Common: *f}
	}
	var audits []authz.AccessAudit
	err := s.db(args.Context()).Transaction(func(tx *gorm.DB) error {
		_, roles, err := found(tx, args.TenantID, args.GroupID)
		if err != nil {
			return err
		}
		touched := []uint64{}
		for _, m := range args.Members {
			at := slices.IndexFunc(roles, func(r authz.GroupRole) bool { return r.ID == m.RoleID })
			if m.RoleID != 0 {
				if at < 0 {
					return refuse(http.StatusNotFound, "group_role_not_found", "the group has no such role")
				}
				if err := s.belongs(args.ServiceArgs, args.TenantID, m); err != nil {
					return err
				}
			}
			var have []authz.GroupMember
			if err := tx.Where("group_id = ? AND user_id = ? AND agent_id = ?", args.GroupID, m.UserID, m.AgentID).Limit(1).Find(&have).Error; err != nil {
				return err
			}
			a := authz.AccessAudit{UserID: m.UserID, AgentID: m.AgentID, Action: "left"}
			switch {
			case len(have) == 0 && m.RoleID == 0, len(have) > 0 && have[0].GroupRoleID == m.RoleID:
				continue
			case len(have) == 0:
				err = tx.Create(&authz.GroupMember{GroupID: args.GroupID, UserID: m.UserID, AgentID: m.AgentID, GroupRoleID: m.RoleID}).Error
			case m.RoleID == 0:
				touched = append(touched, have[0].GroupRoleID)
				err = tx.Delete(&have[0]).Error
			default:
				touched = append(touched, have[0].GroupRoleID)
				err = tx.Model(&have[0]).Update("group_role_id", m.RoleID).Error
			}
			if err != nil {
				return err
			}
			if m.RoleID != 0 {
				touched = append(touched, m.RoleID)
				a.Action, a.Reason = "member", "as "+roles[at].Name
			}
			audits = append(audits, a)
		}
		access, err := accessOf(tx, touched...)
		if err != nil {
			return err
		}
		return s.may(args.ServiceArgs, tx, args.TenantID, access)
	})
	if err != nil {
		return groupservice.SetMembersResponse{Common: *answer(args.ServiceArgs, err)}
	}
	if len(audits) > 0 {
		s.changed(args.ServiceArgs, args.TenantID)
	}
	for _, a := range audits {
		s.audit(args.ServiceArgs, args.TenantID, args.GroupID, a)
	}
	return groupservice.SetMembersResponse{Common: features.OK()}
}
