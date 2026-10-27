package registries

import (
	"context"
	"errors"
	"fmt"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/storage"
)

// ErrContentUnsupported is returned by Purger.Purge when the tenant's
// storage cannot delete by prefix. Nothing has changed when it is returned.
var ErrContentUnsupported = errors.New("registries: the tenant's storage cannot delete a registry's content by prefix")

// ContentResolver finds the blob store holding a tenant's registry content.
type ContentResolver func(ctx context.Context, tenantID string) (storage.Store, error)

// PurgeStore is what a purge needs from the registry store.
type PurgeStore interface {
	MarkPurged(ctx context.Context, tenantID, id string) (Registry, error)
	MarkContentDeleted(ctx context.Context, tenantID, id string) (Registry, error)
}

// PurgeHook deletes what an ecosystem keeps outside the registry's storage
// prefix (its package and version rows) when a registry of that ecosystem is
// purged. PurgeRegistry must be idempotent: a purge that failed part-way is
// repeated.
type PurgeHook interface {
	// Ecosystem is the ecosystem whose registries the hook is called for.
	Ecosystem() ecosystem.Ecosystem
	PurgeRegistry(ctx context.Context, r Registry) error
}

type purgeHookFunc struct {
	ecosystem ecosystem.Ecosystem
	fn        func(ctx context.Context, r Registry) error
}

func (h purgeHookFunc) Ecosystem() ecosystem.Ecosystem                      { return h.ecosystem }
func (h purgeHookFunc) PurgeRegistry(ctx context.Context, r Registry) error { return h.fn(ctx, r) }

// NewPurgeHook adapts fn to a PurgeHook for the ecosystem.
func NewPurgeHook(ecosystem ecosystem.Ecosystem, fn func(ctx context.Context, r Registry) error) PurgeHook {
	return purgeHookFunc{ecosystem: ecosystem, fn: fn}
}

// CatalogForgetter drops the catalog rows of every object under a storage key
// prefix.
type CatalogForgetter interface {
	ForgetPrefix(ctx context.Context, tenantID, prefix string) (int, error)
}

// NewCatalogPurgeHook is the hook that drops the catalog rows of a purged
// registry of the ecosystem, whose objects the purge deleted.
func NewCatalogPurgeHook(ecosystem ecosystem.Ecosystem, catalog CatalogForgetter) PurgeHook {
	return NewPurgeHook(ecosystem, func(ctx context.Context, r Registry) error {
		_, err := catalog.ForgetPrefix(ctx, r.TenantID, StoragePrefix(r.ID))
		return err
	})
}

// Purger purges a removed registry: the admin purge endpoint and the
// retention job both go through it, so there is one implementation.
type Purger struct {
	Store   PurgeStore
	Content ContentResolver
	// Invalidator, if set, is told once the registry is marked purged.
	Invalidator Invalidator
	// Hooks run, for registries of their ecosystem, after the storage
	// prefix is deleted and before the content-deleted time is recorded.
	Hooks []PurgeHook
}

// Purge marks r purged, deletes everything under its storage prefix and
// records that the delete finished. The mark comes first: a purged registry
// can no longer be restored, so the delete cannot race a restore. If the
// delete fails (or the process dies before it finishes) the registry stays
// purged without a content-deleted time, and calling Purge again, which is
// safe for an already purged registry, repeats the delete.
//
// ErrState if the registry is active. ErrContentUnsupported, before anything
// changes, if the storage cannot delete by prefix. It returns the registry
// as last stored and the number of objects deleted.
func (p Purger) Purge(ctx context.Context, r Registry) (Registry, int, error) {
	// Check the storage can do the job before changing any state.
	prefixes, err := p.prefixStore(ctx, r.TenantID)
	if err != nil {
		return r, 0, err
	}
	purged, err := p.Store.MarkPurged(ctx, r.TenantID, r.ID)
	if err != nil {
		return r, 0, err
	}
	if p.Invalidator != nil {
		p.Invalidator.Invalidate(purged)
	}
	deleted, err := prefixes.DeletePrefix(ctx, StoragePrefix(purged.ID))
	if err != nil {
		return purged, 0, fmt.Errorf("registries: delete content of %s: %w", purged.ID, err)
	}
	for _, hook := range p.Hooks {
		if hook.Ecosystem() != purged.Ecosystem {
			continue
		}
		if err := hook.PurgeRegistry(ctx, purged); err != nil {
			return purged, deleted, fmt.Errorf("registries: purge %s rows of %s: %w", purged.Ecosystem, purged.ID, err)
		}
	}
	done, err := p.Store.MarkContentDeleted(ctx, purged.TenantID, purged.ID)
	if err != nil {
		return purged, deleted, err
	}
	return done, deleted, nil
}

// PurgeCache deletes everything a mirror cached under its storage prefix and
// leaves the registry itself as it is. The registry is not marked purged, and
// the ecosystem hooks do not run: they delete the rows of hosted content.
//
// ErrContentUnsupported, before anything is deleted, if the storage cannot
// delete by prefix. It returns the number of objects deleted.
func (p Purger) PurgeCache(ctx context.Context, r Registry) (int, error) {
	prefixes, err := p.prefixStore(ctx, r.TenantID)
	if err != nil {
		return 0, err
	}
	deleted, err := prefixes.DeletePrefix(ctx, StoragePrefix(r.ID))
	if err != nil {
		return 0, fmt.Errorf("registries: delete cache of %s: %w", r.ID, err)
	}
	return deleted, nil
}

func (p Purger) prefixStore(ctx context.Context, tenantID string) (storage.PrefixStore, error) {
	if p.Content == nil {
		return nil, ErrContentUnsupported
	}
	store, err := p.Content(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("registries: resolve content storage: %w", err)
	}
	prefixes, ok := store.(storage.PrefixStore)
	if !ok {
		return nil, ErrContentUnsupported
	}
	return prefixes, nil
}
