// Package storagetest holds test doubles for resolving a tenant's store. In
// kurra every tenant must configure its own bucket; these stand in for that
// configuration in tests.
package storagetest

import (
	"context"
	"sync"

	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/storage/memstore"
)

// Shared resolves every tenant to the same store, for tests that seed or
// inspect one store directly.
type Shared struct{ Store storage.Store }

// ResolveStore implements cache.BucketResolver.
func (s Shared) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return s.Store, true, nil
}

// PerTenant resolves each tenant to its own in-memory store, created on first
// use.
type PerTenant struct {
	mu     sync.Mutex
	stores map[string]*memstore.Store
}

// NewPerTenant returns an empty PerTenant.
func NewPerTenant() *PerTenant { return &PerTenant{stores: make(map[string]*memstore.Store)} }

// ResolveStore implements cache.BucketResolver.
func (p *PerTenant) ResolveStore(_ context.Context, tenantID string) (storage.Store, bool, error) {
	return p.For(tenantID), true, nil
}

// For returns tenantID's store.
func (p *PerTenant) For(tenantID string) *memstore.Store {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.stores[tenantID]
	if !ok {
		s = memstore.New()
		p.stores[tenantID] = s
	}
	return s
}

// None resolves no tenant to a store, as for a tenant that has not
// configured storage yet.
type None struct{}

// ResolveStore implements cache.BucketResolver.
func (None) ResolveStore(context.Context, string) (storage.Store, bool, error) {
	return nil, false, nil
}
