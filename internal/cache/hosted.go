package cache

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// DeliveryConfig is how redirect delivery behaves deployment-wide.
type DeliveryConfig struct {
	// RedirectMinBytes is the smallest object sent to storage with a 307.
	RedirectMinBytes int64
	// PresignTTL is how long a presigned URL stays valid.
	PresignTTL time.Duration
}

// OpenRange opens art in principal's tenant's storage from offset to its
// end: a ranged read where the store supports one, else a full read with the
// first offset bytes skipped. Returns storage.ErrNotFound on a miss.
func (g *Gateway) OpenRange(ctx context.Context, principal auth.Principal, art registry.Artifact, offset int64) (io.ReadCloser, error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return nil, err
	}
	key := storageKey(principal, art)
	if rg, ok := store.(storage.RangeGetter); ok {
		return rg.GetRange(ctx, key, offset)
	}
	rc, err := store.Get(ctx, key)
	if err != nil || offset <= 0 {
		return rc, err
	}
	if _, err := io.CopyN(io.Discard, rc, offset); err != nil {
		_ = rc.Close()
		return nil, fmt.Errorf("cache: skip to %d: %w", offset, err)
	}
	return rc, nil
}

// CheckBlocklist runs art through the manual governance override (deny,
// isolate, quarantine), returning *ErrArtifactBlocked when it refuses art.
// Hosted reads call it themselves, since they don't go through Fetch.
func (g *Gateway) CheckBlocklist(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	return g.checkBlocklist(ctx, principal, art)
}
