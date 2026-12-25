// Package groupdto is the wire types of a tenant's groups (forge 88c).
package groupdto

import (
	"github.com/SgtFlame/foundation/backend/features/authz/services/groupservice"
	"github.com/SgtFlame/foundation/backend/features/rest"
)

type Role struct {
	ID     uint64 `json:"id,string"`
	Name   string `json:"name"`
	People int    `json:"people"`
}

// Access is what a group role gives: an app's role or, with app empty, a
// tenant role.
type Access struct {
	RoleID       uint64 `json:"roleId,string"`
	App          string `json:"app"`
	AppRole      string `json:"appRole"`
	TenantRoleID uint64 `json:"tenantRoleId,string"`
}

type Group struct {
	ID          uint64   `json:"id,string"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Roles       []Role   `json:"roles"`
	JoinRoleID  uint64   `json:"joinRoleId,string"`
	Access      []Access `json:"access"`
	Revision    int      `json:"revision"`
}

type Member struct {
	UserID  uint64 `json:"userId,string"`
	AgentID uint64 `json:"agentId,string"`
	RoleID  uint64 `json:"roleId,string"`
	Name    string `json:"name,omitempty"` // an agent's
}

type Choice struct {
	App          string `json:"app"`
	AppRole      string `json:"appRole"`
	TenantRoleID uint64 `json:"tenantRoleId,string"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Everyone     bool   `json:"everyone"`
}

type InGroup struct {
	GroupID uint64 `json:"groupId,string"`
	Group   string `json:"group"`
	RoleID  uint64 `json:"roleId,string"`
	Role    string `json:"role"`
}

type Holds struct {
	App          string `json:"app"`
	AppRole      string `json:"appRole"`
	TenantRoleID uint64 `json:"tenantRoleId,string"`
	Name         string `json:"name"`
	GroupID      uint64 `json:"groupId,string"`
	Group        string `json:"group"`
	GroupRole    string `json:"groupRole"`
	GrantID      uint64 `json:"grantId,string"`
	Everyone     bool   `json:"everyone"`
}

// TenantRequest names a tenant, and for some operations a group or a
// person in it.
type TenantRequest struct {
	TenantID uint64 `json:"tenantId,string"`
	GroupID  uint64 `json:"groupId,string,omitempty"`
	UserID   uint64 `json:"userId,string,omitempty"`
	AgentID  uint64 `json:"agentId,string,omitempty"`
}

// RoleInput is a role as it is saved; id is left out for a new one, and
// from is the role of the group cloned that it is a copy of.
type RoleInput struct {
	ID   uint64 `json:"id,string,omitempty"`
	Name string `json:"name"`
	From uint64 `json:"from,string,omitempty"`
}

type SaveRequest struct {
	TenantID    uint64      `json:"tenantId,string"`
	GroupID     uint64      `json:"groupId,string,omitempty"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Roles       []RoleInput `json:"roles"`
	Join        string      `json:"join"`
	Revision    int         `json:"revision"`
	Clone       uint64      `json:"clone,string,omitempty"`
	ClonePeople bool        `json:"clonePeople,omitempty"`
}

// MemberInput names a person or an agent; without roleId they are taken
// out of the group.
type MemberInput struct {
	UserID  uint64 `json:"userId,string,omitempty"`
	AgentID uint64 `json:"agentId,string,omitempty"`
	RoleID  uint64 `json:"roleId,string,omitempty"`
}

type SetMembersRequest struct {
	TenantID uint64        `json:"tenantId,string"`
	GroupID  uint64        `json:"groupId,string"`
	Members  []MemberInput `json:"members"`
}

type AccessInput struct {
	RoleID       uint64 `json:"roleId,string"`
	App          string `json:"app"`
	AppRole      string `json:"appRole"`
	TenantRoleID uint64 `json:"tenantRoleId,string,omitempty"`
}

type SetAccessRequest struct {
	TenantID uint64        `json:"tenantId,string"`
	GroupID  uint64        `json:"groupId,string"`
	Access   []AccessInput `json:"access"`
}

type ListResponse struct {
	rest.Status
	Groups []Group `json:"groups"`
}

type SaveResponse struct {
	rest.Status
	Group Group `json:"group"`
}

type MembersResponse struct {
	rest.Status
	Members []Member `json:"members"`
}

type ChoicesResponse struct {
	rest.Status
	Choices []Choice `json:"choices"`
}

type PersonResponse struct {
	rest.Status
	Groups []InGroup `json:"groups"`
	Holds  []Holds   `json:"holds"`
}

func GroupFrom(g groupservice.Group) Group {
	out := Group{ID: g.ID, Name: g.Name, Description: g.Description, JoinRoleID: g.JoinRoleID, Revision: g.Revision, Roles: []Role{}, Access: []Access{}}
	for _, r := range g.Roles {
		out.Roles = append(out.Roles, Role{ID: r.ID, Name: r.Name, People: r.People})
	}
	for _, a := range g.Access {
		out.Access = append(out.Access, Access(a))
	}
	return out
}

func GroupsFrom(gs []groupservice.Group) []Group { return each(gs, GroupFrom) }

func MembersFrom(ms []groupservice.Member) []Member {
	return each(ms, func(m groupservice.Member) Member { return Member(m) })
}

func ChoicesFrom(cs []groupservice.Choice) []Choice {
	return each(cs, func(c groupservice.Choice) Choice { return Choice(c) })
}

func InGroupsFrom(gs []groupservice.InGroup) []InGroup {
	return each(gs, func(g groupservice.InGroup) InGroup { return InGroup(g) })
}

func HoldsFrom(hs []groupservice.Holds) []Holds {
	return each(hs, func(h groupservice.Holds) Holds { return Holds(h) })
}

func each[A, B any](in []A, f func(A) B) []B {
	out := make([]B, len(in))
	for i, a := range in {
		out[i] = f(a)
	}
	return out
}
