package impl

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/index/services/indexservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/kbservice"
	"github.com/SgtFlame/foundation/backend/features/kb/services/volumeservice"
)

// Each tenant's Volumes are indexed into its own store (forge 68s-1), so
// one tenant never finds another's chunks; a tenant with no Volumes finds
// nothing.
func TestIndexPerTenant(t *testing.T) {
	base := t.TempDir()
	stores := map[uint64]*memStore{5: newMemStore(), 9: newMemStore(), 12: newMemStore()}
	s := newService(WithRoot(base), WithEmbedder(&fakeEmbedder{model: "fake-1"}), WithChunkSize(400), WithOverlap(64),
		WithStores(func(_ context.Context, tenant uint64) (indexservice.Store, error) { return stores[tenant], nil }))
	for tenant, text := range map[uint64]string{5: "apple pie and apple tart. " + filler, 9: "banana bread. " + filler} {
		dir := filepath.Join(kbservice.TenantRoot(base, tenant), "handbook")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		marker, _ := json.Marshal(volumeservice.Marker{ID: tenant * 11})
		_ = os.WriteFile(filepath.Join(dir, volumeservice.MarkerFile), marker, 0o644)
		_ = os.WriteFile(filepath.Join(dir, "notes.md"), []byte(text), 0o644)
	}
	as := func(tenant uint64) features.ServiceArgs {
		return features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: tenant}}
	}
	for _, tenant := range []uint64{5, 9} {
		resp := s.IndexFile(indexservice.IndexFileArgs{ServiceArgs: as(tenant), Path: *kbservice.NewVolumePath().Folder("handbook", "notes"), Type: "markdown"})
		if resp.Common.Code != http.StatusOK {
			t.Fatalf("index tenant %d: %+v", tenant, resp.Common)
		}
	}
	if len(stores[5].chunks["handbook/notes.md"]) == 0 || stores[5].chunks["handbook/notes.md"][0].VolumeID != 55 {
		t.Fatalf("tenant 5's store: %+v", stores[5].chunks)
	}
	if c := stores[9].chunks["handbook/notes.md"]; len(c) == 0 || c[0].VolumeID != 99 {
		t.Fatalf("tenant 9's store: %+v", stores[9].chunks)
	}
	find := func(tenant uint64, q string) int {
		r := s.Find(indexservice.FindArgs{ServiceArgs: as(tenant), Query: q, Weight: 0})
		if r.Common.Code != http.StatusOK {
			t.Fatalf("find: %+v", r.Common)
		}
		return len(r.Hits)
	}
	if find(5, "apple") != 1 || find(9, "apple") != 0 || find(9, "banana") != 1 || find(12, "banana") != 0 {
		t.Fatal("a tenant found another tenant's chunks")
	}
	// Reindex walks every tenant's root into its own store
	stores[5].chunks, stores[9].chunks = map[string][]indexservice.Chunk{}, map[string][]indexservice.Chunk{}
	if r := s.Reindex(indexservice.ReindexArgs{ServiceArgs: features.BackgroundArgs(context.Background()), Force: true}); r.Common.Code != http.StatusOK || r.Queued != 2 {
		t.Fatalf("reindex: %+v", r)
	}
}
