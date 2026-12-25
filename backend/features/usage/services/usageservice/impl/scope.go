package impl

import (
	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
)

// ownsAll reports whether the caller may see every user's usage in the tenant.
// Without usage.viewAll a reader sees only their own records, so Records and
// Summary scope to the principal's own user id. It mirrors Capture's gate on
// another user's prompts and replies.
func ownsAll(args features.ServiceArgs) bool {
	resource := authz.Tenant(args.Principal)
	return authz.Check(args.Context(), args.Principal, "usage.viewAll", resource).Allowed
}
