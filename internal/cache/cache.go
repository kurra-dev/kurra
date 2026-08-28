// Package cache is the pull-through cache: check storage for a hit, fetch
// via registry.Adapter and populate storage on a miss. See
// the architecture doc's design decisions for the tenancy-scoping and
// fetch-then-serve tradeoffs.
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
	adapter, ok := g.Registry.Adapter(art.Ecosystem)
	if !ok {
		return nil, false, ErrUnknownEcosystem
	}
	return g.fetch(ctx, principal, art, adapter)
}

// FetchWithAdapter is like Fetch, but uses adapter directly instead of
// looking one up in Registry by art.Ecosystem. For upstreams resolved
// dynamically per-request (see internal/api's OCI hostname dispatch)
// rather than registered once at startup — Registry's ecosystem→adapter
// map has only one slot per ecosystem name, which two different tenants'
// same-labeled ("docker"/"helm") upstreams would otherwise collide over.
func (g *Gateway) FetchWithAdapter(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	return g.fetch(ctx, principal, art, adapter)
}

func (g *Gateway) fetch(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	key := storageKey(principal, art)

	exists, err := g.Storage.Exists(ctx, key)
	if err != nil {
		return nil, false, fmt.Errorf("cache: check storage: %w", err)
	}
	if exists {
		rc, err := g.Storage.Get(ctx, key)
		return rc, true, err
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
