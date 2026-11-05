// Package cache is the pull-through cache: check storage for a hit, fetch
// via registry.Adapter and populate storage on a miss. See
// the architecture doc's design decisions for the tenancy-scoping and
// fetch-then-serve tradeoffs.
//
// This file is the front door: the Fetch* entry points and deliver. The rest
// of the package is laid out by concern: gateway.go (the Gateway, its options
// and New), populate.go (a cold fetch), fill.go and filltail.go (the one fill
// session every miss of a file shares), upstream.go (every call to an
// upstream), metadata.go (live
// metadata), gates.go and namechecks.go (the controls), errors.go and
// collaborators.go (the types a Gateway exchanges with its callers and its
// wired-in services).
package cache

import (
	"context"
	"errors"
	"io"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// FetchWithAdapter resolves art for principal's tenant through adapter,
// serving from cache on a hit or fetching-and-caching on a miss. The bool
// return reports whether this was a cache hit, so the caller can record
// usage accordingly. The adapter is chosen per request: an upstream is a
// tenant's own registry, so one ecosystem name ("docker", "helm") can map to
// a different upstream for every tenant.
func (g *Gateway) FetchWithAdapter(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (io.ReadCloser, bool, error) {
	d, err := g.deliver(ctx, principal, art, adapter, DeliverOptions{})
	return d.Body, d.Hit, err
}

// deliver checks storage for art first (resolveHit: governance and the
// access record); on a miss, it populates storage from adapter before
// serving. Where opts allow, a cached object is answered with a presigned URL
// instead of its bytes; see DeliverOptions.
//
// Every miss is coalesced into one fill session per storage key (see
// fillSession), so N simultaneous requests for the same cold artifact (e.g. a
// CI fleet all restoring the same dependency at once) result in exactly one
// upstream fetch, run apart from all of them: they wait for it to be checked
// and committed to storage, then read it from the fill's local copy, or tail
// it when their client checks the bytes (see Delivery.Tail).
func (g *Gateway) deliver(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions) (Delivery, error) {
	// Tags ctx with the calling principal's organization so
	// internal/registry/transport.go's dial-time/redirect-time checks
	// (which run on one shared *http.Client with no other per-request
	// channel available) can consult that organization's
	// private-network allowlist, if any — see
	// netguard.ContextWithOrgID's doc and
	// the private network allowlist design. Every Fetch*/
	// FetchWithAdapter* entry point funnels through here, so tagging it
	// once at this single choke point covers all of them; the fill below
	// inherits it via the ctx (or context.WithoutCancel(ctx), which
	// preserves values) it's passed.
	ctx = netguard.ContextWithOrgID(ctx, principal.OrganizationID)
	g.markEcosystemActive(art.Ecosystem)
	// A fill of the file already running answers this request too, and one
	// that failed a moment ago answers it with that failure, without a
	// request to storage. A Range request reads storage as usual.
	key := storageKey(principal, art)
	if opts.Offset == 0 {
		if d, ok, err := g.joinRunningFill(ctx, principal, key, art, adapter, opts); ok {
			return d, err
		}
	}
	var store storage.Store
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
			if err == nil {
				return Delivery{Body: rc, Hit: true, Info: infoOf(rc)}, nil
			}
			if !errors.Is(err, storage.ErrNotFound) {
				return Delivery{}, storageFailure("read", err)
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
		rc, offset, err := openFrom(ctx, store, key, opts.Offset)
		switch {
		case err == nil:
			if err := g.clearHit(ctx, principal, art, key, adapter); err != nil {
				_ = rc.Close()
				return Delivery{}, err
			}
			return Delivery{Body: rc, Hit: true, Offset: offset, Info: infoOf(rc)}, nil
		case !errors.Is(err, storage.ErrNotFound):
			return Delivery{}, storageFailure("check", err)
		}
	}
	recordCacheResult(ctx, g, principal.TenantID, art.Ecosystem, false)

	// The fill runs on the gateway's goroutines, not this request's, with
	// ctx's values (the trace, so populate's span is a child of the request
	// that started it) but not its cancellation: this request, like every
	// other one waiting on the fill, stops waiting when its own context ends,
	// and the fill carries on for the rest, or to warm the cache if none is
	// left. Only the fill stop context ends it early. Nothing of the file
	// reaches this request before it has passed every check and is in storage.
	return g.deliverFill(ctx, principal, store, key, art, adapter, opts)
}
