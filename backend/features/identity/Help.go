package identity

import (
	"time"

	"github.com/SgtFlame/foundation/backend/features/db"
)

// Help is an account let into a tenant for a while to find the cause of a
// defect (forge 77b-4, MultiTenant.md): it is in the tenant as KindHelper
// with the Support role and the app roles named, all of which expire at
// Until, and the membership is taken away soon after. The row stays, as the
// record of who was let in.
type Help struct {
	db.Model
	TenantID uint64 `gorm:"index;not null"`
	UserID   uint64 `gorm:"index;not null"`
	// Roles are the names of the app roles given beside Support, one per
	// line, for the Owners to read.
	Roles   string
	StartBy uint64
	Until   time.Time
	EndedAt *time.Time `gorm:"index"`
	EndedBy uint64     // 0: the time was up, or the account or tenant is gone
	ToldAt  *time.Time // when the tenant's Owners were told
}

// How long help lasts: three days unless said, two weeks at most.
const (
	HelpDefault = 3 * 24 * time.Hour
	HelpMost    = 14 * 24 * time.Hour
)
