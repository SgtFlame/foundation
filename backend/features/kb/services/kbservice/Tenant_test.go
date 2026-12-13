package kbservice

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
)

func TestMoveToTenants(t *testing.T) {
	base := t.TempDir()
	// The old layout, with a folder that happens to be named "tenants"
	for _, d := range []string{"projects/veritas", "tenants/notes"} {
		if err := os.MkdirAll(filepath.Join(base, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "projects/veritas/.volume.json"), []byte(`{"id":"7"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 { // idempotent
		if err := MoveToTenants(base); err != nil {
			t.Fatal(err)
		}
	}
	root := TenantRoot(base, 1)
	for _, f := range []string{"projects/veritas/.volume.json", "tenants/notes"} {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			t.Errorf("%s not moved: %v", f, err)
		}
	}
	if ids, _ := Tenants(base); len(ids) != 1 || ids[0] != 1 {
		t.Errorf("tenants = %v", ids)
	}
	// A new tenant's root is left alone at the next start
	if err := os.MkdirAll(TenantRoot(base, 5), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MoveToTenants(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(TenantRoot(base, 5)); err != nil {
		t.Error(err)
	}
}

func TestMoveCutShort(t *testing.T) {
	base := t.TempDir()
	root := TenantRoot(base, 1)
	if err := os.MkdirAll(filepath.Join(root, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, movedMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MoveToTenants(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "a")); err != nil {
		t.Error("moved twice")
	}
}

func TestNewBaseAndTenantOf(t *testing.T) {
	base := filepath.Join(t.TempDir(), "kb")
	if err := MoveToTenants(base); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(TenantRoot(base, 3), "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MoveToTenants(base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(TenantRoot(base, 3), "x")); err != nil {
		t.Fatal("a new base's tenants moved")
	}
	id, root, ok := TenantOfFile(base, filepath.Join(TenantRoot(base, 3), "x", "a.md"))
	if !ok || id != 3 || root != TenantRoot(base, 3) {
		t.Errorf("TenantOfFile = %d %s %v", id, root, ok)
	}
	if _, _, ok := TenantOfFile(base, filepath.Join(base, "x.md")); ok {
		t.Error("a file outside the tenants")
	}
	if RootFor(base, features.Principal{}) != TenantRoot(base, 1) {
		t.Error("no tenant is the default")
	}
	if !Within(TenantRoot(base, 3), filepath.Join(TenantRoot(base, 3), "x")) || Within(TenantRoot(base, 3), TenantRoot(base, 30)) {
		t.Error("Within")
	}
}
