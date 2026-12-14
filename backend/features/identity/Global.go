package identity

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"gorm.io/gorm"
)

// GlobalTenantName is the global tenant's name until the guest hosts' brand
// names it (forge 68e-1).
const GlobalTenantName = "Axiom"

// EnsureGlobalTenant makes the global tenant's row (forge 68e-1: it hosts
// the deployment's global spaces, with no members) named name, once, and
// then gives the Global spaces administrator role to the root tenant's
// Owners, or, without a root tenant, to the Super Administrators. A later
// call only renames it when name changed. It tells whether it made it.
func EnsureGlobalTenant(ctx context.Context, gdb *gorm.DB, name string) (bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = GlobalTenantName
	}
	made := false
	err := gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var t Tenant
		err := tx.First(&t, features.GlobalTenantID).Error
		if err == nil {
			if t.Name != name {
				return tx.Model(&Tenant{}).Where("id = ?", features.GlobalTenantID).Update("name", name).Error
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Create(&Tenant{Model: db.Model{ID: features.GlobalTenantID}, Name: name}).Error; err != nil {
			return err
		}
		made = true
		var admins []uint64
		if err := tx.Model(&authz.RoleGrant{}).Where("role_id = ? AND resource = ? AND agent_id = 0", authz.RoleOwner, authz.Resource("tenant", features.RootTenantID)).
			Distinct().Pluck("user_id", &admins).Error; err != nil {
			return err
		}
		if len(admins) == 0 {
			if err := tx.Model(&authz.RoleGrant{}).Where("role_id = ? AND resource = ? AND agent_id = 0", authz.RoleSuperAdmin, authz.OnApp).
				Distinct().Pluck("user_id", &admins).Error; err != nil {
				return err
			}
		}
		for _, u := range admins {
			if u == 0 {
				continue
			}
			if err := Grant(ctx, tx, authz.GrantArgs{UserID: u, RoleID: authz.RoleGlobalSpacesAdmin, Resource: authz.Resource("tenant", features.GlobalTenantID)}); err != nil {
				return err
			}
		}
		return nil
	})
	Changed()
	if err != nil {
		return false, log.Wrap(err)
	}
	if made {
		log.Info(ctx, "made the global tenant %d, %s", features.GlobalTenantID, name)
	}
	return made, nil
}

// MembersAnywhere answers whether a user is an enabled member (not a guest)
// of any tenant (forge 68e-1: in the global tenant, a members audience is
// every Axiom member), from a short cache, since row rules ask it for
// every record they check.
func MembersAnywhere(gdb *gorm.DB) authz.MemberAnywhere {
	type entry struct {
		member bool
		at     time.Time
	}
	var mu sync.Mutex
	cache := map[uint64]entry{}
	return func(ctx context.Context, user uint64) bool {
		if gdb == nil || user == 0 {
			return false
		}
		mu.Lock()
		e, ok := cache[user]
		mu.Unlock()
		if ok && time.Since(e.at) < 15*time.Second {
			return e.member
		}
		var n int64
		err := gdb.WithContext(ctx).Model(&Membership{}).
			Joins("JOIN users ON users.id = memberships.user_id").
			Where("memberships.user_id = ? AND memberships.kind <> ? AND memberships.tenant_id <> ? AND users.disabled = ?", user, KindGuest, features.GlobalTenantID, false).
			Count(&n).Error
		member := err == nil && n > 0
		mu.Lock()
		if len(cache) > 10000 {
			clear(cache)
		}
		cache[user] = entry{member, time.Now()}
		mu.Unlock()
		return member
	}
}
