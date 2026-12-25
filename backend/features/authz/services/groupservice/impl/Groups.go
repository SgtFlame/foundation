package impl

import (
	"net/http"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"gorm.io/gorm"
)

// The most a name holds, and roles a group has.
const (
	maxName  = 80
	maxRoles = 12
)

func (s *service) List(args groupservice.ListArgs) groupservice.ListResponse {
	if f := s.open(args.ServiceArgs, args.TenantID); f != nil {
		return groupservice.ListResponse{Common: *f}
	}
	out, err := s.groups(args.Context(), args.TenantID, 0)
	if err != nil {
		return groupservice.ListResponse{Common: *internal(args.ServiceArgs, err)}
	}
	return groupservice.ListResponse{Common: features.OK(), Groups: out}
}

// named is the roles a save names, trimmed, or why they cannot be.
func named(in []groupservice.Role, join string) ([]groupservice.Role, error) {
	if len(in) == 0 {
		in = []groupservice.Role{{Name: "Manager"}, {Name: "Member"}, {Name: "Reader"}}
	}
	if len(in) > maxRoles {
		return nil, refuse(http.StatusBadRequest, "invalid_group", "a group has at most %d roles", maxRoles)
	}
	out := make([]groupservice.Role, 0, len(in))
	has := func(name string) bool {
		return slices.ContainsFunc(out, func(r groupservice.Role) bool { return strings.EqualFold(r.Name, name) })
	}
	for _, r := range in {
		r.Name = strings.TrimSpace(r.Name)
		if r.Name == "" || len(r.Name) > maxName {
			return nil, refuse(http.StatusBadRequest, "invalid_group", "a group's role needs a name of at most %d characters", maxName)
		}
		if has(r.Name) {
			return nil, refuse(http.StatusBadRequest, "invalid_group", "the group has two roles named %s", r.Name)
		}
		out = append(out, r)
	}
	if join != "" && !has(join) {
		return nil, refuse(http.StatusBadRequest, "invalid_group", "the group has no role named %s for new members", join)
	}
	return out, nil
}

func (s *service) Save(args groupservice.SaveArgs) groupservice.SaveResponse {
	if f := s.open(args.ServiceArgs, args.TenantID); f != nil {
		return groupservice.SaveResponse{Common: *f}
	}
	join := strings.TrimSpace(args.Join)
	name := strings.TrimSpace(args.Name)
	id := args.GroupID
	var audits []authz.AccessAudit
	err := s.db(args.Context()).Transaction(func(tx *gorm.DB) error {
		if name == "" || len(name) > maxName {
			return refuse(http.StatusBadRequest, "invalid_group", "a group needs a name of at most %d characters", maxName)
		}
		source, want, err := cloned(tx, args)
		if err != nil {
			return err
		}
		roles, err := named(want, join)
		if err != nil {
			return err
		}
		var same int64
		if err := tx.Model(&authz.TenantGroup{}).Where("tenant_id = ? AND lower(name) = lower(?) AND id <> ?", args.TenantID, name, id).Count(&same).Error; err != nil {
			return err
		}
		if same > 0 {
			return refuse(http.StatusConflict, "group_exists", "there is a group named %s already", name)
		}
		g := authz.TenantGroup{TenantID: args.TenantID}
		var had []authz.GroupRole
		if id != 0 {
			if g, had, err = found(tx, args.TenantID, id); err != nil {
				return err
			}
			if g.Revision != args.Revision {
				return refuse(http.StatusConflict, "stale_revision", "someone else changed this group: look again before you save")
			}
		} else if err := tx.Create(&g).Error; err != nil {
			return err
		}
		id = g.ID
		joinID, copies := uint64(0), map[uint64]authz.GroupRole{}
		for i, r := range roles {
			row := authz.GroupRole{GroupID: g.ID}
			if r.ID != 0 {
				at := slices.IndexFunc(had, func(h authz.GroupRole) bool { return h.ID == r.ID })
				if at < 0 {
					return refuse(http.StatusNotFound, "group_role_not_found", "the group has no such role as %s", r.Name)
				}
				row = had[at]
				had = slices.Delete(had, at, at+1)
			}
			row.Name, row.Position = r.Name, i
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
			if r.From != 0 {
				copies[r.From] = row
			}
			if join != "" && strings.EqualFold(r.Name, join) {
				joinID = row.ID
			}
		}
		for _, gone := range had {
			var n int64
			if err := tx.Model(&authz.GroupMember{}).Where("group_role_id = ?", gone.ID).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return refuse(http.StatusConflict, "group_role_in_use", "%s is held in the group: give those who hold it another role first", gone.Name)
			}
			if err := tx.Where("group_role_id = ?", gone.ID).Delete(&authz.GroupAccess{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&gone).Error; err != nil {
				return err
			}
		}
		if audits, err = s.copyInto(args, tx, g.ID, copies); err != nil {
			return err
		}
		if source.ID != 0 {
			audits = append([]authz.AccessAudit{{Action: "made", Reason: name + ", a copy of " + source.Name}}, audits...)
		}
		if joinID != 0 && joinID != g.JoinRoleID {
			// every later member is given it without anyone asking again
			access, err := accessOf(tx, joinID)
			if err != nil {
				return err
			}
			if err := s.may(args.ServiceArgs, tx, args.TenantID, access); err != nil {
				return err
			}
		}
		g.Name, g.Description, g.JoinRoleID = name, strings.TrimSpace(args.Description), joinID
		g.Revision++
		return tx.Save(&g).Error
	})
	if err != nil {
		return groupservice.SaveResponse{Common: *answer(args.ServiceArgs, err)}
	}
	s.changed(args.ServiceArgs, args.TenantID)
	if len(audits) == 0 {
		did := "changed"
		if args.GroupID == 0 {
			did = "made"
		}
		audits = []authz.AccessAudit{{Action: did, Reason: name}}
	}
	for _, a := range audits {
		s.audit(args.ServiceArgs, args.TenantID, id, a)
	}
	out, err := s.groups(args.Context(), args.TenantID, id)
	if err != nil || len(out) == 0 {
		return groupservice.SaveResponse{Common: *internal(args.ServiceArgs, err)}
	}
	return groupservice.SaveResponse{Common: features.OK(), Group: out[0]}
}

func (s *service) Delete(args groupservice.DeleteArgs) groupservice.DeleteResponse {
	if f := s.open(args.ServiceArgs, args.TenantID); f != nil {
		return groupservice.DeleteResponse{Common: *f}
	}
	var g authz.TenantGroup
	err := s.db(args.Context()).Transaction(func(tx *gorm.DB) error {
		var held []uint64
		var err error
		if g, _, err = found(tx, args.TenantID, args.GroupID); err != nil {
			return err
		}
		// what nobody holds is taken from nobody
		if err := tx.Model(&authz.GroupMember{}).Where("group_id = ?", g.ID).Distinct().Pluck("group_role_id", &held).Error; err != nil {
			return err
		}
		access, err := accessOf(tx, held...)
		if err != nil {
			return err
		}
		if err := s.may(args.ServiceArgs, tx, args.TenantID, access); err != nil {
			return err
		}
		return authz.DeleteGroup(tx, g.ID)
	})
	if err != nil {
		return groupservice.DeleteResponse{Common: *answer(args.ServiceArgs, err)}
	}
	s.changed(args.ServiceArgs, args.TenantID)
	s.audit(args.ServiceArgs, args.TenantID, args.GroupID, authz.AccessAudit{Action: "deleted", Reason: g.Name})
	return groupservice.DeleteResponse{Common: features.OK()}
}
