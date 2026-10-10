// Package cache is the pull-through cache: check storage for a hit, fetch
// via registry.Adapter and populate storage on a miss. See
// the architecture doc's design decisions for the tenancy-scoping and
// fetch-then-serve tradeoffs.
//
// This file is the front door: the Fetch* entry points and deliver. The rest
// of the package is laid out by concern: gateway.go (the Gateway, its options
// and New), populate.go (a cold fetch), direct.go (streaming a fetch while it
// is stored), upstream.go (every call to an upstream), metadata.go (live
// metadata), gates.go and namechecks.go (the controls), errors.go and
// collaborators.go (the types a Gateway exchanges with its callers and its
// wired-in services).
package cache

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// Fetch resolves art for principal's tenant, serving from cache on
// a hit or fetching-and-caching on a miss. The bool return reports whether
// this was a cache hit, so the caller can record usage accordingly.
// Always uses FetchModeCacheFirst, ignoring Gateway.Settings — see
// FetchWithMode for a mode resolved from tenant/org policy.
func (g *Gateway) Fetch(ctx context.Context, principal auth.Principal, art registry.Artifact) (io.ReadCloser, bool, error) {
	adapter, ok := g.Registry.Adapter(art.Ecosystem)
	if !ok {
		return nil, false, ErrUnknownEcosystem
	}
	return g.fetchMode(ctx, principal, art, adapter, FetchModeCacheFirst)
}

// FetchWithAdapter is like Fetch, but uses adapter directly instead of
// looking one up in Registry by art.Ecosystem. For upstreams resolved
// dynamically per-request (see internal/api's OCI hostname dispatch)
// rather than registered once at startup — Registry's ecosystem→adapter
// map has only one slot per ecosystem name, which two different tenants'
// same-labeled ("docker"/"helm") upstreams would otherwise collide over.
// Always uses FetchModeCacheFirst, ignoring Gateway.Settings — see
// FetchWithAdapterAndMode.
func (g *Gateway) FetchWithAdapter(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	return g.fetchMode(ctx, principal, art, adapter, FetchModeCacheFirst)
}

// FetchWithMode is like Fetch, but resolves FetchMode from principal's
// tenant's effective settings (via Gateway.Settings) instead of always
// using FetchModeCacheFirst. Falls back to FetchModeCacheFirst if
// Gateway.Settings is nil or the lookup fails.
func (g *Gateway) FetchWithMode(ctx context.Context, principal auth.Principal, art registry.Artifact) (io.ReadCloser, bool, error) {
	adapter, ok := g.Registry.Adapter(art.Ecosystem)
	if !ok {
		return nil, false, ErrUnknownEcosystem
	}
	return g.fetchWithMode(ctx, principal, art, adapter)
}

// FetchWithAdapterAndMode combines FetchWithAdapter and FetchWithMode —
// see both.
func (g *Gateway) FetchWithAdapterAndMode(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	return g.fetchWithMode(ctx, principal, art, adapter)
}

// FetchWithAdapterMode is FetchWithAdapter with the fetch mode decided by the
// caller instead of the tenant's settings, for a registry that carries its
// own mode.
func (g *Gateway) FetchWithAdapterMode(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, mode FetchMode) (io.ReadCloser, bool, error) {
	return g.fetchMode(ctx, principal, art, adapter, mode)
}

func (g *Gateway) fetchWithMode(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	return g.fetchMode(ctx, principal, art, adapter, g.tenantFetchMode(ctx, principal, art))
}

// tenantFetchMode is the fetch mode principal's tenant's settings pick for
// art. A lookup error falls back to the safe default rather than failing the
// request — same posture as a credential lookup failure in fetchUpstream.
func (g *Gateway) tenantFetchMode(ctx context.Context, principal auth.Principal, art registry.Artifact) FetchMode {
	if g.Settings != nil {
		if settings, err := g.Settings.EffectiveSettings(ctx, principal.TenantID); err == nil {
			return ResolveFetchMode(settings, art.Ecosystem)
		}
	}
	return FetchModeCacheFirst
}

// fetchMode is deliver for a caller that always wants the bytes.
func (g *Gateway) fetchMode(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, mode FetchMode) (io.ReadCloser, bool, error) {
	d, err := g.deliver(ctx, principal, art, adapter, mode, DeliverOptions{})
	return d.Body, d.Hit, err
}

// deliver checks storage for art first (resolveHit: governance and the
// access record); on a miss, it either populates storage from adapter
// before serving (FetchModeCacheFirst) or streams upstream directly while
// populating storage in the background (FetchModeDirect) — see FetchMode's
// doc comment. Where opts allow, a cached object is answered with a
// presigned URL instead of its bytes; see DeliverOptions.
//
// FetchModeCacheFirst misses are coalesced through inflight, so N
// simultaneous requests for the same cold artifact (e.g. a CI fleet all
// restoring the same dependency at once) result in exactly one upstream
// fetch — the rest wait for it to land in storage, then read it from
// there like any other hit. FetchModeDirect deliberately does not
// coalesce — see fetchDirect.
func (g *Gateway) deliver(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, mode FetchMode, opts DeliverOptions) (Delivery, error) {
	// Tags ctx with the calling principal's organization so
	// internal/registry/transport.go's dial-time/redirect-time checks
	// (which run on one shared *http.Client with no other per-request
	// channel available) can consult that organization's
	// private-network allowlist, if any — see
	// netguard.ContextWithOrgID's doc and
	// the private network allowlist design. Every Fetch*/
	// FetchWithAdapter* entry point funnels through here, so tagging it
	// once at this single choke point covers all of them; fetchDirect/
	// populate below inherit it via the ctx (or context.WithoutCancel(ctx),
	// which preserves values) they're passed.
	ctx = netguard.ContextWithOrgID(ctx, principal.OrganizationID)
	g.markEcosystemActive(art.Ecosystem)
	var store storage.Store
	var key string
	if opts.Redirect {
		// A redirect needs the object's size, so it asks for it first.
		hit, found, err := g.resolveHit(ctx, principal, art, adapter)
		if err != nil {
			return Delivery{}, err
		}
		store, key = hit.Store, hit.Key
		if found {
			if p, ok := g.presignForDelivery(ctx, store, key, hit.Size, opts); ok {
				return Delivery{Hit: true, Redirect: &p}, nil
			}
			rc, err := store.Get(ctx, key)
			// An object deleted between the Stat and the Get (evicted, or a
			// failed write cleaned up) is served as the miss it now is.
			if !errors.Is(err, storage.ErrNotFound) {
				return Delivery{Body: rc, Hit: true}, err
			}
		}
	} else {
		// A stream needs nothing but the read, so it is the only request to
		// storage: the object either opens or is a miss. The controls run on
		// the open object before any of it is returned.
		var err error
		if store, err = g.storageFor(ctx, principal.TenantID); err != nil {
			return Delivery{}, err
		}
		key = storageKey(principal, art)
		rc, err := store.Get(ctx, key)
		switch {
		case err == nil:
			if err := g.clearHit(ctx, principal, art, key, adapter); err != nil {
				_ = rc.Close()
				return Delivery{}, err
			}
			return Delivery{Body: rc, Hit: true}, nil
		case !errors.Is(err, storage.ErrNotFound):
			return Delivery{}, fmt.Errorf("cache: check storage: %w", err)
		}
	}
	recordCacheResult(ctx, g, art.Ecosystem, false)

	if mode == FetchModeDirect {
		// The bytes are on their way to the client as they are stored;
		// there is nothing to redirect to yet.
		rc, err := g.fetchDirect(ctx, principal, store, key, art, adapter)
		return Delivery{Body: rc}, err
	}

	// context.WithoutCancel(ctx), not ctx itself or context.Background():
	// populate may be serving several coalesced callers at once (see
	// inflight below), so one of them disconnecting shouldn't abort the
	// fetch out from under the others — but it keeps ctx's real trace
	// context (values, including the active span), just not its
	// Done()/cancellation. populate's own span therefore becomes a real
	// child of the triggering request's span, same trace ID, rather than
	// an independently-rooted trace merely linked back to it. Only the
	// caller that actually wins the singleflight race and triggers
	// populate is the one whose trace this ends up nested under — the
	// others just wait on it, contributing no span of their own. See
	// the architecture doc.
	populateCtx := context.WithoutCancel(ctx)
	if err := g.inflight.DoCtx(ctx, key, func() error {
		return g.populateShared(populateCtx, store, key, principal, art, adapter)
	}); err != nil {
		return Delivery{}, err
	}

	// The object exists now, stored by this request or by the one this waited
	// on. It is cleared against the policy as it stands now, like any other
	// stored object, so a request that waited is held to the same controls
	// as one that did not. A cache_first miss may then redirect like a hit.
	if err := g.clearToServe(ctx, principal, art, key, adapter); err != nil {
		return Delivery{}, err
	}
	if opts.Redirect {
		if size, ok, err := statKey(ctx, store, key); err == nil && ok {
			if p, ok := g.presignForDelivery(ctx, store, key, size, opts); ok {
				return Delivery{Redirect: &p}, nil
			}
		}
	}
	rc, err := store.Get(ctx, key)
	return Delivery{Body: rc}, err
}
