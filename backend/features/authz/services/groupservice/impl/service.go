package impl

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"gorm.io/gorm"
)

var log = logging.In("authz").Tags("groups")

// Deps are what the service works on.
type Deps struct {
	Policy *authz.Policy
	// Tenant tells whether there is such a tenant.
	Tenant func(ctx context.Context, tenant uint64) (bool, error)
	// Member tells whether the user is a member of the tenant, not a guest.
	Member func(ctx context.Context, tenant, user uint64) (bool, error)
	// Changed is told after who is in a tenant's groups, or what they give,
	// changed (forge 88e: what follows groups by a copy, such as a space's
	// memberships, catches up); nil for nobody.
	Changed func(ctx context.Context, tenant uint64)
}

type service struct{ deps func() Deps }

var (
	instance groupservice.Service
	once     sync.Once
)

// CreateService returns the singleton groupservice.Service; deps is given
// late. Later calls return the existing instance.
func CreateService(deps func() Deps) groupservice.Service {
	once.Do(func() { instance = New(deps) })
	return instance
}

// New returns a service of its own, not the singleton, for tests.
func New(deps func() Deps) groupservice.Service { return &service{deps: deps} }

func (s *service) pol() *authz.Policy { return s.deps().Policy }

// changed drops what is remembered of access and tells whoever follows
// the tenant's groups.
func (s *service) changed(args features.ServiceArgs, tenant uint64) {
	s.pol().Changed()
	if tell := s.deps().Changed; tell != nil {
		tell(args.Context(), tenant)
	}
}

func (s *service) db(ctx context.Context) *gorm.DB { return s.pol().DB().WithContext(ctx) }

func internal(args features.ServiceArgs, err error) *features.ServiceResponse {
	return args.Fail(http.StatusInternalServerError, log.Wrap(err))
}

// refusal is an error whose message the caller reads, carried out of a
// transaction.
type refusal struct {
	status uint16
	code   string
	msg    string
}

func (r refusal) Error() string { return r.msg }

func refuse(status uint16, code, format string, a ...any) error {
	return refusal{status, code, log.Errorf(format, a...).Error()}
}

// answer is err as a response: a refusal as it is, anything else a 500.
func answer(args features.ServiceArgs, err error) *features.ServiceResponse {
	var r refusal
	if errors.As(err, &r) {
		return args.Fail(r.status, log.Code(r.code).Public(r.msg).New(r.msg))
	}
	return internal(args, err)
}

// open checks the caller and the tenant.
func (s *service) open(args features.ServiceArgs, tenant uint64) *features.ServiceResponse {
	if tenant == 0 || tenant == features.GlobalTenantID {
		return answer(args, refuse(http.StatusBadRequest, "bad_tenant", "tenant %d has no groups", tenant))
	}
	res := authz.Resource("tenant", tenant)
	if err := authz.Check(args.Context(), args.Principal, "tenant.manageGroups", res).Err("tenant.manageGroups", res); err != nil {
		return args.Fail(authz.Status, err)
	}
	if ask := s.deps().Tenant; ask != nil && tenant != features.LocalTenantID {
		if ok, err := ask(args.Context(), tenant); err != nil {
			return internal(args, err)
		} else if !ok {
			return answer(args, refuse(http.StatusNotFound, "tenant_not_found", "there is no such tenant"))
		}
	}
	return nil
}

// found is a group of the tenant with its roles in order.
func found(tx *gorm.DB, tenant, id uint64) (authz.TenantGroup, []authz.GroupRole, error) {
	var g authz.TenantGroup
	err := tx.Where("tenant_id = ?", tenant).First(&g, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return g, nil, refuse(http.StatusNotFound, "group_not_found", "there is no such group")
	}
	if err != nil {
		return g, nil, err
	}
	var roles []authz.GroupRole
	if err := tx.Where("group_id = ?", id).Find(&roles).Error; err != nil {
		return g, nil, err
	}
	authz.SortGroupRoles(roles)
	return g, roles, nil
}

// accessOf is what some of a group's roles give.
func accessOf(tx *gorm.DB, roles ...uint64) ([]authz.GroupAccess, error) {
	var out []authz.GroupAccess
	err := tx.Where("group_role_id IN ?", roles).Order("id").Find(&out).Error
	return out, err
}

// may refuses unless the caller may grant every role that access gives.
func (s *service) may(args features.ServiceArgs, tx *gorm.DB, tenant uint64, access []authz.GroupAccess) error {
	roles, err := s.pol().GroupAccessRoles(tx, tenant, access)
	if err != nil {
		return err
	}
	seen := map[uint64]bool{}
	for _, r := range roles {
		if seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		if d := s.pol().MayGrant(args.Context(), args.Principal, r, authz.Resource("tenant", tenant)); !d.Allowed {
			return refuse(authz.Status, "access_denied", "You may not give or take the role %s: %s", r.Name, d.Reason)
		}
	}
	return nil
}

func (s *service) audit(args features.ServiceArgs, tenant, group uint64, a authz.AccessAudit) {
	a.Kind, a.ActorID, a.TenantID, a.Resource = authz.AuditGroup, args.Principal.UserID, tenant, authz.GroupResource(tenant, group)
	s.pol().Audit(args.Context(), a)
}

// groups reads the tenant's groups, or one of them.
func (s *service) groups(ctx context.Context, tenant, only uint64) ([]groupservice.Group, error) {
	q := s.db(ctx).Where("tenant_id = ?", tenant)
	if only != 0 {
		q = q.Where("id = ?", only)
	}
	var rows []authz.TenantGroup
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	ids := make([]uint64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	var roles []authz.GroupRole
	if err := s.db(ctx).Where("group_id IN ?", ids).Find(&roles).Error; err != nil {
		return nil, err
	}
	authz.SortGroupRoles(roles)
	var access []authz.GroupAccess
	if err := s.db(ctx).Where("group_id IN ?", ids).Order("id").Find(&access).Error; err != nil {
		return nil, err
	}
	var counts []struct {
		GroupRoleID uint64
		N           int
	}
	if err := s.db(ctx).Model(&authz.GroupMember{}).Select("group_role_id, count(*) AS n").Where("group_id IN ?", ids).Group("group_role_id").Scan(&counts).Error; err != nil {
		return nil, err
	}
	people := map[uint64]int{}
	for _, c := range counts {
		people[c.GroupRoleID] = c.N
	}
	out := []groupservice.Group{}
	for _, r := range rows {
		g := groupservice.Group{ID: r.ID, Name: r.Name, Description: r.Description, JoinRoleID: r.JoinRoleID, Revision: r.Revision, Roles: []groupservice.Role{}, Access: []groupservice.Access{}}
		for _, x := range roles {
			if x.GroupID == r.ID {
				g.Roles = append(g.Roles, groupservice.Role{ID: x.ID, Name: x.Name, People: people[x.ID]})
			}
		}
		for _, a := range access {
			if a.GroupID == r.ID {
				g.Access = append(g.Access, groupservice.Access{RoleID: a.GroupRoleID, App: a.AppID, AppRole: a.AppRole, TenantRoleID: a.RoleID})
			}
		}
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b groupservice.Group) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}
