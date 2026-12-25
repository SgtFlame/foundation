package impl

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"gorm.io/gorm"
)

// offered tells whether a group of the tenant may be given role.
func (s *service) offered(r authz.Role, tenant uint64) bool {
	return s.pol().GroupMay(r, tenant) && !r.ByApp
}

// gave is the audit of what a group's role gives in an app, or with app
// empty in the tenant.
func gave(role, gives, app string) authz.AccessAudit {
	return authz.AccessAudit{Action: "access", Reason: fmt.Sprintf("%s gives %s in %s", role, gives, cmp.Or(app, "the tenant"))}
}

func (s *service) SetAccess(args groupservice.SetAccessArgs) groupservice.SetAccessResponse {
	if f := s.open(args.ServiceArgs, args.TenantID); f != nil {
		return groupservice.SetAccessResponse{Common: *f}
	}
	var audits []authz.AccessAudit
	err := s.db(args.Context()).Transaction(func(tx *gorm.DB) error {
		_, roles, err := found(tx, args.TenantID, args.GroupID)
		if err != nil {
			return err
		}
		var touched []authz.GroupAccess
		for _, c := range args.Access {
			at := slices.IndexFunc(roles, func(r authz.GroupRole) bool { return r.ID == c.RoleID })
			if at < 0 {
				return refuse(http.StatusNotFound, "group_role_not_found", "the group has no such role")
			}
			want := authz.GroupAccess{GroupID: args.GroupID, GroupRoleID: c.RoleID, AppID: c.App, AppRole: c.AppRole, RoleID: c.TenantRoleID}
			if c.App != "" {
				want.RoleID = 0
			} else {
				want.AppRole = ""
			}
			var have []authz.GroupAccess
			if err := tx.Where("group_role_id = ? AND app_id = ?", c.RoleID, c.App).Limit(1).Find(&have).Error; err != nil {
				return err
			}
			gives := want.AppRole != "" || want.RoleID != 0
			if len(have) > 0 && have[0].AppRole == want.AppRole && have[0].RoleID == want.RoleID || len(have) == 0 && !gives {
				continue
			}
			name := "nothing"
			if gives {
				got, err := s.pol().GroupAccessRoles(tx, args.TenantID, []authz.GroupAccess{want})
				if err != nil {
					return err
				}
				if len(got) == 0 || !s.offered(got[0], args.TenantID) {
					return refuse(http.StatusNotFound, "role_not_found", "there is no such role for a group to give")
				}
				name = got[0].Name
				touched = append(touched, want)
			}
			if len(have) > 0 {
				touched = append(touched, have[0])
				if err := tx.Delete(&have[0]).Error; err != nil {
					return err
				}
			}
			if gives {
				if err := tx.Create(&want).Error; err != nil {
					return err
				}
			}
			audits = append(audits, gave(roles[at].Name, name, c.App))
		}
		return s.may(args.ServiceArgs, tx, args.TenantID, touched)
	})
	if err != nil {
		return groupservice.SetAccessResponse{Common: *answer(args.ServiceArgs, err)}
	}
	if len(audits) > 0 {
		s.changed(args.ServiceArgs, args.TenantID)
	}
	for _, a := range audits {
		s.audit(args.ServiceArgs, args.TenantID, args.GroupID, a)
	}
	return groupservice.SetAccessResponse{Common: features.OK()}
}

func (s *service) Choices(args groupservice.ChoicesArgs) groupservice.ChoicesResponse {
	if f := s.open(args.ServiceArgs, args.TenantID); f != nil {
		return groupservice.ChoicesResponse{Common: *f}
	}
	all, err := s.pol().Roles()
	if err != nil {
		return groupservice.ChoicesResponse{Common: *internal(args.ServiceArgs, err)}
	}
	out := []groupservice.Choice{}
	// in the order the roles were made: an app's as its manifest lists them
	for _, id := range slices.Sorted(maps.Keys(all)) {
		r := all[id]
		if !s.offered(r, args.TenantID) {
			continue
		}
		c := groupservice.Choice{App: r.App, AppRole: r.AppRole, Name: r.Name, Description: r.Description, Everyone: r.Members}
		if r.App == "" {
			c.TenantRoleID = r.ID
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b groupservice.Choice) int { return strings.Compare(a.App, b.App) })
	return groupservice.ChoicesResponse{Common: features.OK(), Choices: out}
}

func (s *service) Person(args groupservice.PersonArgs) groupservice.PersonResponse {
	if f := s.open(args.ServiceArgs, args.TenantID); f != nil {
		return groupservice.PersonResponse{Common: *f}
	}
	fail := func(err error) groupservice.PersonResponse {
		return groupservice.PersonResponse{Common: *answer(args.ServiceArgs, err)}
	}
	if err := s.belongs(args.ServiceArgs, args.TenantID, groupservice.Member{UserID: args.UserID, AgentID: args.AgentID}); err != nil {
		return fail(err)
	}
	in := []groupservice.InGroup{}
	groups, err := s.groups(args.Context(), args.TenantID, 0)
	if err != nil {
		return fail(err)
	}
	var rows []authz.GroupMember
	if err := s.db(args.Context()).Where("user_id = ? AND agent_id = ?", args.UserID, args.AgentID).Find(&rows).Error; err != nil {
		return fail(err)
	}
	for _, g := range groups {
		for _, m := range rows {
			for _, r := range g.Roles {
				if m.GroupID == g.ID && r.ID == m.GroupRoleID {
					in = append(in, groupservice.InGroup{GroupID: g.ID, Group: g.Name, RoleID: r.ID, Role: r.Name})
				}
			}
		}
	}
	p := features.Principal{Kind: features.PrincipalUser, UserID: args.UserID, TenantID: args.TenantID}
	if args.AgentID != 0 {
		p = features.Principal{Kind: features.PrincipalAgent, AgentID: args.AgentID, TenantID: args.TenantID}
	}
	e, err := s.pol().EffectiveFor(p)
	if err != nil {
		return fail(err)
	}
	holds := []groupservice.Holds{}
	tenant := authz.Resource("tenant", args.TenantID)
	for _, h := range e.Grants {
		onApp := h.Role.App != "" && h.Grant.Resource == tenant+"/app:"+h.Role.App
		if h.Grant.Resource != tenant && h.Grant.Resource != authz.OnApp && !onApp {
			continue // one record's, or another tenant's
		}
		x := groupservice.Holds{App: h.Role.App, AppRole: h.Role.AppRole, Name: h.Role.Name, GroupID: h.Grant.GroupID, Group: h.Grant.Group, GroupRole: h.Grant.GroupRole,
			GrantID: h.Grant.ID, Everyone: h.Grant.ID == 0 && h.Grant.GroupID == 0}
		if x.App == "" {
			x.TenantRoleID = h.Role.ID
		}
		holds = append(holds, x)
	}
	slices.SortStableFunc(holds, func(a, b groupservice.Holds) int { return strings.Compare(a.App, b.App) })
	return groupservice.PersonResponse{Common: features.OK(), Groups: in, Holds: holds}
}
