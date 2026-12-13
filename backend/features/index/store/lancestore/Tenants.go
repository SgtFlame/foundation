package lancestore

import (
	"context"
	"errors"
	"sync"

	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/index/services/indexservice"
)

// Tenants keeps each tenant's chunks in its own LanceDB directory
// (db.TenantDir, forge 68s-1), each table opened when first used.
type Tenants struct {
	root       string
	dimensions int

	mu     sync.Mutex
	stores map[uint64]*Store
}

// OpenTenants keeps the tenants' chunk tables under root (the LanceDB root,
// <data-dir>/lancedb).
func OpenTenants(root string, dimensions int) *Tenants {
	return &Tenants{root: root, dimensions: dimensions, stores: map[uint64]*Store{}}
}

// For opens tenant's table, creating it on first use.
func (t *Tenants) For(ctx context.Context, tenant uint64) (indexservice.Store, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.stores[tenant]; ok {
		return s, nil
	}
	s, err := Open(ctx, db.TenantDir(t.root, tenant), t.dimensions)
	if err != nil {
		return nil, err
	}
	t.stores[tenant] = s
	return s, nil
}

// Close closes every opened table.
func (t *Tenants) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	var errs []error
	for id, s := range t.stores {
		errs = append(errs, s.Close())
		delete(t.stores, id)
	}
	return errors.Join(errs...)
}
