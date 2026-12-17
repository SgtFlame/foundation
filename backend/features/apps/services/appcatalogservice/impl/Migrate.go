package impl

import (
	"context"

	"github.com/SgtFlame/foundation/backend/features/apps/catalog"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// offeredMark is the one-time work OfferInstalled did.
const offeredMark = "offered-installed"

// OfferInstalled offers each tenant the applications it has, once in the
// life of the deployment: offers came (forge 88a) after tenants had apps,
// and one installed then must not read as withdrawn. Later starts do
// nothing, so a withdrawn offer stays withdrawn.
func OfferInstalled(ctx context.Context, gdb *gorm.DB, d Deps, tenants []uint64) error {
	if len(catalog.Packages.All(d.Registry)) == 0 {
		return nil // a server with no packages leaves it to one that has them
	}
	var n int64
	if err := gdb.WithContext(ctx).Model(&catalog.Mark{}).Where("name = ?", offeredMark).Count(&n).Error; err != nil || n > 0 {
		return err
	}
	have := map[uint64][]string{}
	for _, t := range tenants {
		if s, ok := d.Projections.(interface {
			Settle(context.Context, uint64, string) error
		}); ok {
			if err := s.Settle(ctx, t, installs.Projector); err != nil {
				return err
			}
		}
		all, err := installs.All(ctx, d.Projections, t)
		if err != nil {
			return err
		}
		for app, in := range all {
			if p, ok := catalog.Find(d.Registry, app); ok && p.Offerable() && in.Installed() {
				have[t] = append(have[t], app)
			}
		}
	}
	return gdb.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for t, list := range have {
			for _, app := range list {
				if err := offerTo(tx, app, t, 0); err != nil {
					return err
				}
			}
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&catalog.Mark{Name: offeredMark}).Error
	})
}
