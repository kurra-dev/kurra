// Package tenantpurge permanently deletes a removed tenant: the objects its
// registries keep in storage first, then the tenant row and with it every
// row that references the tenant. Audit events carry no reference to the
// tenant and stay.
//
// A purge has two steps. The admin request only marks the tenant (Begin), and
// a background job finishes the work (Complete), so a tenant of any size can
// be purged without a request that outlives its connection.
package tenantpurge

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// Store is what a purge needs from the tenant store;
// tenancy.OrgTenantStore is the implementation.
type Store interface {
	BeginTenantPurge(ctx context.Context, organizationID, id string) (time.Time, error)
	FinishTenantPurge(ctx context.Context, organizationID, id string) error
}

// RegistryLister lists a tenant's registries.
type RegistryLister interface {
	// ListIDs returns the id of every registry of the tenant, whatever its
	// state: a removed or purged registry may still have objects.
	ListIDs(ctx context.Context, tenantID string) ([]string, error)
}

// Purger purges removed tenants.
type Purger struct {
	Store      Store
	Registries RegistryLister
	// Content finds the blob store holding the tenant's registry content. A
	// nil store with a nil error means the tenant has no storage configured,
	// so there is nothing to delete. The bucket itself belongs to the
	// tenant and is never touched, only the objects kurra put there.
	Content registries.ContentResolver
	// Invalidate, if set, is called with the tenant's id once the purge is
	// marked and again once the tenant is deleted.
	Invalidate func(tenantID string)
}

// Begin marks the removed tenant t as being purged and returns when it was
// marked. A marked tenant can no longer be restored, so Complete cannot race
// a restore. Beginning an already marked tenant is not an error.
//
// registries.ErrContentUnsupported, before anything changes, if the storage
// cannot delete by prefix. tenancy.ErrNotFound if the tenant is not removed.
func (p Purger) Begin(ctx context.Context, t tenancy.Tenant) (time.Time, error) {
	if _, err := p.prefixStore(ctx, t.ID); err != nil {
		return time.Time{}, err
	}
	started, err := p.Store.BeginTenantPurge(ctx, t.OrganizationID, t.ID)
	if err != nil {
		return time.Time{}, err
	}
	p.invalidate(t.ID)
	return started, nil
}

// Complete deletes the objects under every registry's storage prefix of the
// marked tenant t, then the tenant row. If anything fails the tenant stays
// removed and marked, and calling Complete again repeats the work. It
// returns the number of objects deleted.
func (p Purger) Complete(ctx context.Context, t tenancy.Tenant) (int, error) {
	prefixes, err := p.prefixStore(ctx, t.ID)
	if err != nil {
		return 0, err
	}
	ids, err := p.Registries.ListIDs(ctx, t.ID)
	if err != nil {
		return 0, fmt.Errorf("tenantpurge: list registries: %w", err)
	}
	deleted := 0
	if prefixes != nil {
		for _, id := range ids {
			n, err := prefixes.DeletePrefix(ctx, registries.StoragePrefix(id))
			deleted += n
			if err != nil {
				return deleted, fmt.Errorf("tenantpurge: delete content of registry %s: %w", id, err)
			}
		}
	}
	if err := p.Store.FinishTenantPurge(ctx, t.OrganizationID, t.ID); err != nil {
		return deleted, err
	}
	p.invalidate(t.ID)
	return deleted, nil
}

// ContentFrom adapts resolve, which reports a tenant with no storage as the
// error notConfigured, to Purger.Content. A nil resolve stays nil, which makes
// every purge refuse rather than skip its content.
func ContentFrom(resolve registries.ContentResolver, notConfigured error) registries.ContentResolver {
	if resolve == nil {
		return nil
	}
	return func(ctx context.Context, tenantID string) (storage.Store, error) {
		store, err := resolve(ctx, tenantID)
		if errors.Is(err, notConfigured) {
			return nil, nil
		}
		return store, err
	}
}

// prefixStore returns the tenant's store as a PrefixStore, or nil when the
// tenant has no storage.
func (p Purger) prefixStore(ctx context.Context, tenantID string) (storage.PrefixStore, error) {
	if p.Content == nil {
		return nil, registries.ErrContentUnsupported
	}
	store, err := p.Content(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("tenantpurge: resolve content storage: %w", err)
	}
	if store == nil {
		return nil, nil
	}
	prefixes, ok := store.(storage.PrefixStore)
	if !ok {
		return nil, registries.ErrContentUnsupported
	}
	return prefixes, nil
}

func (p Purger) invalidate(tenantID string) {
	if p.Invalidate != nil {
		p.Invalidate(tenantID)
	}
}
