package impl

import (
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/usage"
	"github.com/SgtFlame/foundation/backend/features/usage/services/usageservice"
)

// A person sees only their own usage; usage.viewAll (an admin) sees everyone's,
// in both Records and Summary.
func TestUsageScopedToOwnerWithoutViewAll(t *testing.T) {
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
	// 7 and 8 are ordinary readers (Viewer); 9 is an admin (holds usage.viewAll).
	for user, role := range map[uint64]uint64{7: authz.RoleViewer, 8: authz.RoleViewer, 9: authz.RoleAdmin} {
		if err := gdb.Create(&authz.RoleGrant{UserID: user, RoleID: role, Resource: "tenant:1"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	pol.Changed()
	authz.Install(pol)
	t.Cleanup(func() { authz.Install(nil) })

	// Two of user 7's rows, three of user 8's, all in tenant 1.
	for i := 0; i < 2; i++ {
		if err := gdb.Create(&usage.Record{Tenanted: db.Tenanted{TenantID: 1}, UserID: 7}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3; i++ {
		if err := gdb.Create(&usage.Record{Tenanted: db.Tenanted{TenantID: 1}, UserID: 8}).Error; err != nil {
			t.Fatal(err)
		}
	}

	s := &service{db: gdb}
	argsFor := func(user uint64) features.ServiceArgs {
		return features.ServiceArgs{Principal: features.Principal{Kind: features.PrincipalUser, UserID: user, TenantID: 1}}
	}

	// Records: each reader sees only their own; the admin sees all five.
	cases := []struct {
		user uint64
		want int64
		only uint64 // 0 means any owner allowed
	}{
		{7, 2, 7},
		{8, 3, 8},
		{9, 5, 0},
	}
	for _, c := range cases {
		resp := s.Records(usageservice.RecordsArgs{ServiceArgs: argsFor(c.user)})
		if resp.Common.Code != 200 {
			t.Fatalf("user %d Records: %+v", c.user, resp.Common)
		}
		if resp.Total != c.want {
			t.Errorf("user %d Records total = %d, want %d", c.user, resp.Total, c.want)
		}
		for _, r := range resp.Records {
			if c.only != 0 && r.UserID != c.only {
				t.Errorf("user %d Records has a row owned by %d", c.user, r.UserID)
			}
		}
	}

	// Summary totals follow the same scope.
	for _, c := range cases {
		resp := s.Summary(usageservice.SummaryArgs{ServiceArgs: argsFor(c.user)})
		if resp.Common.Code != 200 {
			t.Fatalf("user %d Summary: %+v", c.user, resp.Common)
		}
		if resp.Totals.Requests != c.want {
			t.Errorf("user %d Summary requests = %d, want %d", c.user, resp.Totals.Requests, c.want)
		}
	}
}
