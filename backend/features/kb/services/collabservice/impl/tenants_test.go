package impl

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
)

// Every tenant has its own root (forge 68s-1): one tenant opens its own
// file of a name another tenant also has, and a room's id lets no one of
// another tenant in.
func TestRoomsStayInTheirTenant(t *testing.T) {
	base := t.TempDir()
	for _, tenant := range []uint64{5, 9} {
		volume := filepath.Join(kbservice.TenantRoot(base, tenant), "handbook")
		if err := os.MkdirAll(volume, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(volume, volumeservice.MarkerFile), []byte(`{"id":"`+map[uint64]string{5: "55", 9: "99"}[tenant]+`"}`), 0o644)
		_ = os.WriteFile(filepath.Join(volume, "intro.md"), []byte(map[uint64]string{5: "five", 9: "nine"}[tenant]), 0o644)
	}
	s := newService(WithRoot(base), WithGracePeriod(time.Hour), WithFileEvents(volumeservice.NewFileEvents()))
	as := func(tenant uint64) features.ServiceArgs {
		return features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: tenant}}
	}
	path := *kbservice.NewVolumePath().Folder("handbook", "intro")
	five := s.OpenFile(collabservice.OpenFileArgs{ServiceArgs: as(5), Path: path, Type: "markdown"})
	nine := s.OpenFile(collabservice.OpenFileArgs{ServiceArgs: as(9), Path: path, Type: "markdown"})
	if five.Common.Code != 200 || nine.Common.Code != 200 || five.FileID == nine.FileID {
		t.Fatalf("each tenant's own room: %+v %+v", five, nine)
	}
	if r := s.room(five.FileID); r == nil || !kbservice.Within(kbservice.TenantRoot(base, 5), r.doc.(fileDoc).file) {
		t.Fatal("tenant 5's room holds another file")
	}
	resp := s.Collaborate(collabservice.CollaborateArgs{ServiceArgs: as(9), FileID: five.FileID, Conn: newFakeConn()})
	if resp.Common.Code != authz.Status {
		t.Fatalf("tenant 9 joined tenant 5's room: %+v", resp.Common)
	}
}
