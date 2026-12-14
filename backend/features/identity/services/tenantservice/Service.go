package tenantservice

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/identity"
)

// Service manages tenants and their members, for administrators
// (the Tenant editor; documentation/MultiTenant.md › Built in slice 10).
type Service interface {
	List(args ListArgs) ListResponse
	Create(args CreateArgs) CreateResponse
	Rename(args RenameArgs) RenameResponse
	// Delete removes a tenant and its memberships, ending its sessions. The
	// default tenant cannot be deleted. The tenant's content stays in the
	// tenant database and its LanceDB directory for now.
	Delete(args DeleteArgs) DeleteResponse
	Members(args MembersArgs) MembersResponse
	// AddMember adds a member, or makes a guest a member (forge 26j-4a:
	// keeping their grants), with identity.DefaultMemberRole.
	AddMember(args AddMemberArgs) AddMemberResponse
	// AddGuest adds a guest by email (forge 26j-4a): a person who never
	// signs in to the tenant, with no role until one is granted. A user
	// with that email is reused (a member elsewhere stays one there), else
	// one is made with no password. At most the service's guest cap
	// (WithMaxGuests) per tenant.
	AddGuest(args AddGuestArgs) AddGuestResponse
	// RemoveMember ends the user's sessions in the tenant.
	RemoveMember(args RemoveMemberArgs) RemoveMemberResponse
}

// Summary is a tenant with its member count.
type Summary struct {
	identity.Tenant
	Members int64
}

type ListArgs struct {
	features.ServiceArgs
}

type ListResponse struct {
	Common  features.ServiceResponse
	Tenants []Summary
}

type CreateArgs struct {
	features.ServiceArgs
	Name string
}

type CreateResponse struct {
	Common features.ServiceResponse
	Tenant identity.Tenant
}

type RenameArgs struct {
	features.ServiceArgs
	TenantID uint64
	Name     string
}

type RenameResponse struct {
	Common features.ServiceResponse
	Tenant identity.Tenant
}

type DeleteArgs struct {
	features.ServiceArgs
	TenantID uint64
}

type DeleteResponse struct {
	Common features.ServiceResponse
}

type MembersArgs struct {
	features.ServiceArgs
	TenantID uint64
}

type MembersResponse struct {
	Common features.ServiceResponse
	Users  []identity.User
	Roles  map[uint64][]string // the role names each member holds on the tenant
	Guests map[uint64]bool     // the users who are guests there (forge 26j-4a)
}

type AddMemberArgs struct {
	features.ServiceArgs
	TenantID uint64
	UserID   uint64
}

type AddMemberResponse struct {
	Common features.ServiceResponse
}

type AddGuestArgs struct {
	features.ServiceArgs
	TenantID uint64
	Email    string
	Name     string
	// Space adds a guest who only joins spaces (forge 68c-2): counted
	// against Allowance, the tenant's space guests allowance, apart from
	// the cap on other guests; 0 is no limit (global spaces).
	Space     bool
	Allowance int
}

type AddGuestResponse struct {
	Common features.ServiceResponse
	UserID uint64
	// Member is true when the address is already a member's of the tenant
	// and Space was asked (forge 68c-2): nothing was added, and UserID is
	// the member's.
	Member bool
}

type RemoveMemberArgs struct {
	features.ServiceArgs
	TenantID uint64
	UserID   uint64
}

type RemoveMemberResponse struct {
	Common features.ServiceResponse
}
