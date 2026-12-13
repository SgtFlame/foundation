package kbservice

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
)

// Every tenant has its own knowledge base root (forge 68s-1,
// documentation/MultiTenant.md › Changed in forge 68s-1):
// <kb-root>/tenants/<tenantId>/. Services keep the configured root (the
// base) and resolve every path through the principal's tenant with
// RootFor, so a tenant never names another's folders.

// TenantsFolder is the folder under the base holding the tenants' roots.
const TenantsFolder = "tenants"

// movedMarker is written in the base once the single-tenant layout moved
// into tenant 1's root. Its name is dotted, so no folder can take it.
const movedMarker = ".tenants"

// movingFolder holds tenant 1's entries while they move; a start that
// finds it finishes the move.
const movingFolder = ".tenants-moving"

// TenantRoot is tenant's knowledge base root under base.
func TenantRoot(base string, tenant uint64) string {
	return filepath.Join(base, TenantsFolder, strconv.FormatUint(tenant, 10))
}

// RootFor is the root of p's tenant. A principal naming no tenant (work
// from before tenants) is the default tenant's.
func RootFor(base string, p features.Principal) string {
	tenant := p.TenantID
	if tenant == 0 {
		tenant = features.LocalTenantID
	}
	return TenantRoot(base, tenant)
}

// TenantOfFile tells which tenant's root under base holds file, and that
// root.
func TenantOfFile(base, file string) (uint64, string, bool) {
	rel, err := filepath.Rel(filepath.Join(base, TenantsFolder), file)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return 0, "", false
	}
	first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	id, err := strconv.ParseUint(first, 10, 64)
	if err != nil || id == 0 {
		return 0, "", false
	}
	return id, TenantRoot(base, id), true
}

// Within tells whether p lies in root (or is root).
func Within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Tenants lists the tenants that have a root under base.
func Tenants(base string) ([]uint64, error) {
	entries, err := os.ReadDir(filepath.Join(base, TenantsFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []uint64
	for _, e := range entries {
		if id, err := strconv.ParseUint(e.Name(), 10, 64); e.IsDir() && err == nil && id > 0 {
			out = append(out, id)
		}
	}
	return out, nil
}

// MoveToTenants moves the single-tenant layout, where the default tenant's
// Volumes sat in base itself, into tenant 1's root, once: it does nothing
// once base holds its marker, and a new base only gets the marker. A move
// cut short is finished at the next start; a failure is returned.
func MoveToTenants(base string) error {
	marker := filepath.Join(base, movedMarker)
	if _, err := os.Stat(marker); err == nil {
		return nil
	}
	done := func() error { return os.WriteFile(marker, []byte("tenants/<id>\n"), 0o644) }
	tenant1 := TenantRoot(base, features.LocalTenantID)
	if _, err := os.Stat(filepath.Join(tenant1, movedMarker)); err == nil {
		return done() // moved, but cut short before the marker
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	moving := filepath.Join(base, movingFolder)
	if err := os.MkdirAll(moving, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == movingFolder {
			continue
		}
		to := filepath.Join(moving, e.Name())
		if _, err := os.Stat(to); err == nil {
			return fmt.Errorf("kb: cannot move %s into the default tenant's root: it is already there", e.Name())
		}
		if err := os.Rename(filepath.Join(base, e.Name()), to); err != nil {
			return err
		}
	}
	// A dotted file in the moved root tells a later start that the move is
	// ours, even if a folder of the old layout was named "tenants"
	if err := os.WriteFile(filepath.Join(moving, movedMarker), nil, 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(base, TenantsFolder), 0o755); err != nil {
		return err
	}
	if err := os.Rename(moving, tenant1); err != nil {
		return err
	}
	return done()
}
