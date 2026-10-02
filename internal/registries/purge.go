package registries

import (
	"context"
	"errors"
	"fmt"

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

// Purger purges a removed registry: the admin purge endpoint and the
// retention job both go through it, so there is one implementation.
type Purger struct {
	Store   PurgeStore
	Content ContentResolver
	// Invalidator, if set, is told once the registry is marked purged.
	Invalidator Invalidator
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
	done, err := p.Store.MarkContentDeleted(ctx, purged.TenantID, purged.ID)
	if err != nil {
		return purged, deleted, err
	}
	return done, deleted, nil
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
