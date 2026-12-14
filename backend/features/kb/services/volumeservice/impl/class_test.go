package impl

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/dataclass"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
)

// A Volume is internal until classified (forge 64f-2); its class covers
// its folders and shows in listings.
func TestVolumeClass(t *testing.T) {
	base := t.TempDir()
	root := kbservice.TenantRoot(base, 1)
	_ = os.MkdirAll(root, 0o755)
	s := &service{root: base, events: volumeservice.NewFileEvents()}
	args := features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}
	path := func(f ...string) kbservice.VolumePath { return *kbservice.NewVolumePath().Folder(f...) }
	if err := os.MkdirAll(filepath.Join(root, "deals", "acme"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := s.CreateVolume(volumeservice.CreateVolumeArgs{ServiceArgs: args, Path: path("deals")}); r.Common.Code != 200 {
		t.Fatalf("volume: %+v", r.Common)
	}
	inner := filepath.Join(root, "deals", "acme")
	if c := volumeservice.ClassOf(root, inner); c != dataclass.Internal {
		t.Fatalf("default class %q", c)
	}
	if r := s.SetClass(volumeservice.SetClassArgs{ServiceArgs: args, Path: path("deals"), Class: "secret"}); r.Common.Code != 400 {
		t.Fatalf("unknown class: %+v", r.Common)
	}
	if r := s.SetClass(volumeservice.SetClassArgs{ServiceArgs: args, Path: path("deals", "acme"), Class: dataclass.MNPI}); r.Common.Code != 400 {
		t.Fatalf("a folder is no Volume: %+v", r.Common)
	}
	if r := s.SetClass(volumeservice.SetClassArgs{ServiceArgs: args, Path: path("deals"), Class: dataclass.MNPI}); r.Common.Code != 200 {
		t.Fatalf("set: %+v", r.Common)
	}
	marker, err := volumeservice.ReadMarker(filepath.Join(root, "deals"))
	if err != nil || marker.Class != dataclass.MNPI || marker.ID == 0 {
		t.Fatalf("marker %+v %v", marker, err)
	}
	if c := volumeservice.ClassOf(root, inner); c != dataclass.MNPI {
		t.Fatalf("class %q", c)
	}
	list := s.ListFolder(volumeservice.ListFolderArgs{ServiceArgs: args})
	if len(list.Folders) != 1 || list.Folders[0].Class != dataclass.MNPI {
		t.Fatalf("listing %+v", list.Folders)
	}
	if in := s.ListFolder(volumeservice.ListFolderArgs{ServiceArgs: args, Path: path("deals", "acme")}); in.Class != dataclass.MNPI {
		t.Fatalf("inside %+v", in)
	}
	// Back to the default, which is not written
	s.SetClass(volumeservice.SetClassArgs{ServiceArgs: args, Path: path("deals"), Class: dataclass.Internal})
	if marker, _ := volumeservice.ReadMarker(filepath.Join(root, "deals")); marker.Class != "" {
		t.Fatalf("default written: %+v", marker)
	}
}
