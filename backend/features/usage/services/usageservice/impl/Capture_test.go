package impl

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/usage"
	"github.com/SgtFlame/foundation/backend/features/usage/services/usageservice"
)

// A person reads their own captured prompts; another's take usage.viewAll.
func TestCaptureOfAnotherPerson(t *testing.T) {
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, append(usage.Models(), authz.Models()...)...); err != nil {
		t.Fatal(err)
	}
	reg := extensions.NewRegistry()
	authz.Contribute(reg)
	usage.ContributeAccess(reg)
	pol := authz.NewPolicy(gdb, reg)
	for user, role := range map[uint64]uint64{7: authz.RoleViewer, 8: authz.RoleViewer, 9: authz.RoleAdmin} {
		if err := gdb.Create(&authz.RoleGrant{UserID: user, RoleID: role, Resource: "tenant:1"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	pol.Changed()
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })
	rec := usage.Record{Tenanted: db.Tenanted{TenantID: 1}, UserID: 7, Captured: true}
	if err := gdb.Create(&rec).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Create(&usage.Capture{Tenanted: db.Tenanted{TenantID: 1}, RecordID: rec.ID, System: "private"}).Error; err != nil {
		t.Fatal(err)
	}
	s := &service{db: gdb}
	for user, code := range map[uint64]int{7: http.StatusOK, 8: http.StatusForbidden, 9: http.StatusOK} {
		args := features.ServiceArgs{Principal: features.Principal{Kind: features.PrincipalUser, UserID: user, TenantID: 1}}
		if got := s.Capture(usageservice.CaptureArgs{ServiceArgs: args, RecordID: rec.ID}); int(got.Common.Code) != code {
			t.Errorf("user %d: %+v, want %d", user, got.Common, code)
		}
	}
}
