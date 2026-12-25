// Package groupservice manages a tenant's groups (forge 88c,
// documentation/RBAC.md › Groups): their roles, who is in them, and which
// role of each app, and which tenant role, each of their roles gives.
package groupservice

import "github.com/SgtFlame/foundation/backend/features"

// Service: every operation names the tenant it works on, so whoever
// administers several need not sign in to each, and needs
// tenant.manageGroups there. Whatever would give someone a role, or take
// it away, also needs every permission of that role (Policy.MayGrant).
type Service interface {
	// List is the tenant's groups, by name, with their roles and access.
	List(args ListArgs) ListResponse
	// Save makes a group (GroupID 0) or changes one: its name,
	// description, roles and who joins it by themselves; 409 when the
	// revision is stale, group_exists when another has the name, and
	// group_role_in_use when a role someone holds is left out. A new group
	// may be a copy of another (Clone), refused whole when the caller may
	// not give a role the copy would.
	Save(args SaveArgs) SaveResponse
	// Delete deletes a group with what it gave.
	Delete(args DeleteArgs) DeleteResponse
	// Members is who is in a group.
	Members(args MembersArgs) MembersResponse
	// SetMembers adds people and agents to a group, changes the role they
	// hold in it, or with RoleID 0 takes them out: all of them, or none.
	SetMembers(args SetMembersArgs) SetMembersResponse
	// SetAccess changes what a group's roles give: all of the cells, or
	// none. A cell with neither AppRole nor TenantRoleID gives nothing.
	SetAccess(args SetAccessArgs) SetAccessResponse
	// Choices is the roles a group of the tenant may give: its apps' but
	// those the apps grant themselves, and the tenant's own.
	Choices(args ChoicesArgs) ChoicesResponse
	// Person is the groups a person or an agent is in, and every role they
	// hold on the tenant with what gives it.
	Person(args PersonArgs) PersonResponse
}

// Role is one of a group's own roles.
type Role struct {
	ID     uint64
	Name   string
	People int // how many people and agents hold it
	// From is, in a save that clones a group, the role of that group this
	// one is a copy of; 0 for none.
	From uint64
}

// Access is what a group role gives: an app's role, or with App empty a
// tenant role.
type Access struct {
	RoleID       uint64 // the group's role
	App          string
	AppRole      string // the role's id in the app's manifest
	TenantRoleID uint64
}

type Group struct {
	ID          uint64
	Name        string
	Description string
	Roles       []Role
	JoinRoleID  uint64 // the role every new member of the tenant is given, 0 for none
	Access      []Access
	Revision    int
}

// Member is a person, or with AgentID an agent.
type Member struct {
	UserID  uint64
	AgentID uint64
	RoleID  uint64
	Name    string // an agent's, when listed
}

type ListArgs struct {
	features.ServiceArgs
	TenantID uint64
}

type ListResponse struct {
	Common features.ServiceResponse
	Groups []Group
}

// SaveArgs: Roles is the whole list in order, ID 0 for a new one, and
// empty for a new group with Manager, Member and Reader. Join names the
// role every new member of the tenant is given, or is empty.
//
// Clone, for a new group, is a group of the same tenant to copy: each role
// gives what the role it is From gives, and with ClonePeople whoever holds
// that role holds this one. Empty Roles are then all of that group's. Who
// joins by themselves is not copied: Join says it.
type SaveArgs struct {
	features.ServiceArgs
	TenantID    uint64
	GroupID     uint64
	Name        string
	Description string
	Roles       []Role
	Join        string
	Revision    int
	Clone       uint64
	ClonePeople bool
}

type SaveResponse struct {
	Common features.ServiceResponse
	Group  Group
}

type DeleteArgs struct {
	features.ServiceArgs
	TenantID uint64
	GroupID  uint64
}

type DeleteResponse struct {
	Common features.ServiceResponse
}

type MembersArgs struct {
	features.ServiceArgs
	TenantID uint64
	GroupID  uint64
}

type MembersResponse struct {
	Common  features.ServiceResponse
	Members []Member
}

type SetMembersArgs struct {
	features.ServiceArgs
	TenantID uint64
	GroupID  uint64
	Members  []Member
}

type SetMembersResponse struct {
	Common features.ServiceResponse
}

type SetAccessArgs struct {
	features.ServiceArgs
	TenantID uint64
	GroupID  uint64
	Access   []Access
}

type SetAccessResponse struct {
	Common features.ServiceResponse
}

type ChoicesArgs struct {
	features.ServiceArgs
	TenantID uint64
}

// Choice is a role a group may give: an app's, or with App empty the
// tenant role TenantRoleID.
type Choice struct {
	App          string
	AppRole      string
	TenantRoleID uint64
	Name         string
	Description  string
	Everyone     bool // every member of the tenant holds it already
}

type ChoicesResponse struct {
	Common  features.ServiceResponse
	Choices []Choice
}

type PersonArgs struct {
	features.ServiceArgs
	TenantID uint64
	UserID   uint64
	AgentID  uint64
}

// InGroup is a group someone is in.
type InGroup struct {
	GroupID uint64
	Group   string
	RoleID  uint64
	Role    string
}

// Holds is a role someone holds on the tenant, given by a group or, with
// GroupID 0, to them directly (GrantID) or to everyone.
type Holds struct {
	App          string
	AppRole      string
	TenantRoleID uint64
	Name         string
	GroupID      uint64
	Group        string
	GroupRole    string
	GrantID      uint64
	Everyone     bool
}

type PersonResponse struct {
	Common features.ServiceResponse
	Groups []InGroup
	Holds  []Holds
}
