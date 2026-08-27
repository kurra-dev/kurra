// Package cache orchestrates a pull-through fetch: check storage.Store for
// a cached copy; on a miss, fetch the artifact from its registry.Adapter,
// write it to storage, then serve it. Storage keys are tenant/project
// scoped here, at the orchestration layer — registry.Artifact itself stays
// ecosystem-pure, and tenancy is layered on top rather than baked into the
// adapter interface (see the product scope doc's Phase 1 plan).
//
// A cache miss is fetched fully into storage before being served back,
// rather than streamed through to the client while being written. That
// keeps this milestone simple and guarantees an entry is never left
// truncated by a client that disconnects mid-download — package artifacts
// are typically small enough that the extra latency is an acceptable
// trade for now. Streaming cache-through is a reasonable follow-on
// optimization once this is proven.
package cache

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/therealgambo/cachegate/internal/auth"
	"github.com/therealgambo/cachegate/internal/registry"
	"github.com/therealgambo/cachegate/internal/storage"
)

// ErrUnknownEcosystem is returned when no adapter is registered for the
// artifact's ecosystem.
var ErrUnknownEcosystem = errors.New("cache: unknown ecosystem")

// Gateway ties the registry, storage, and tenancy layers together into the
// actual pull-through cache.
type Gateway struct {
	Registry *registry.Manager
	Storage  storage.Store
}

// New returns a Gateway over the given registry and storage.
func New(reg *registry.Manager, store storage.Store) *Gateway {
	return &Gateway{Registry: reg, Storage: store}
}

// Fetch resolves art for principal's tenant/project, serving from cache on
// a hit or fetching-and-caching on a miss. The bool return reports whether
// this was a cache hit, so the caller can record usage accordingly.
func (g *Gateway) Fetch(ctx context.Context, principal auth.Principal, art registry.Artifact) (io.ReadCloser, bool, error) {
	key := storageKey(principal, art)

	exists, err := g.Storage.Exists(ctx, key)
	if err != nil {
		return nil, false, fmt.Errorf("cache: check storage: %w", err)
	}
	if exists {
		rc, err := g.Storage.Get(ctx, key)
		return rc, true, err
	}

	adapter, ok := g.Registry.Adapter(art.Ecosystem)
	if !ok {
		return nil, false, ErrUnknownEcosystem
	}

	upstream, err := adapter.Fetch(ctx, art)
	if err != nil {
		return nil, false, fmt.Errorf("cache: fetch upstream: %w", err)
	}
	defer upstream.Close()

	if _, err := g.Storage.Put(ctx, key, upstream); err != nil {
		return nil, false, fmt.Errorf("cache: write storage: %w", err)
	}

	rc, err := g.Storage.Get(ctx, key)
	return rc, false, err
}

// storageKey scopes an artifact's cache key to a tenant and, optionally, a
// project.
func storageKey(principal auth.Principal, art registry.Artifact) string {
	project := principal.ProjectID
	if project == "" {
		project = "_"
	}
	return fmt.Sprintf("%s/%s/%s", principal.TenantID, project, art.CacheKey())
}
