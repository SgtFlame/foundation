package identity

import (
	"context"

	"github.com/SgtFlame/foundation/backend/features/authz"
	"gorm.io/gorm"
)

// Guests (forge 26j-4a, MultiTenant.md › Changed in forge 26j-4a): a guest
// membership puts a person in a tenant who never signs in there. Sessions
// never start in it (TenantFor, refresh), switching tenants never offers
// it, and a guest holds no role until someone grants one, never Owner,
// Administrator or an app's role not meant for guests (authz.GuestMay).
// A person may be a member of one tenant and a guest of another.

// GuestFinder answers authz.IsGuest from the guest memberships in gdb (the
// application database): wire it with authz.SetGuests.
func GuestFinder(gdb *gorm.DB) authz.GuestFinder {
	return func(ctx context.Context, tx *gorm.DB, tenant, user uint64) (bool, error) {
		if tx == nil {
			tx = gdb
		}
		var n int64
		err := tx.WithContext(ctx).Model(&Membership{}).Where("tenant_id = ? AND user_id = ? AND kind = ?", tenant, user, KindGuest).Count(&n).Error
		return n > 0, err
	}
}
