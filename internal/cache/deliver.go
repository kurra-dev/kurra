package cache

import (
	"context"
	"io"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// DeliverOptions shape how Deliver answers.
type DeliverOptions struct {
	// Mode is the fetch mode a lower layer (a registry) asks for on a miss;
	// nil uses the tenant's fetch_mode. A fetch_mode or fetch_mode_overrides
	// entry the organization sets for the ecosystem takes precedence over it.
	Mode *FetchMode
	// Redirect asks for a presigned URL instead of the bytes. The caller
	// sets it only for a GET of a redirectable route on a registry whose
	// effective delivery mode is redirect. Deliver still streams when the
	// object is smaller than MinBytes, its size is unknown, the store can't
	// presign, or the miss is fetched in direct mode.
	Redirect bool
	// MinBytes is the smallest object Deliver redirects.
	MinBytes int64
	// Presign is passed to the store's presigner.
	Presign storage.PresignOptions
	// Offset asks for a cached object's bytes from this one on, for a client
	// resuming a download. Deliver honours it only when it streams a hit from a
	// store that can read from an offset; Delivery.Offset says what it did.
	Offset int64
	// NoTail keeps a miss waiting for its fill's commit even when its client
	// checks the bytes (see Delivery.Tail): a request for a range, which a
	// tail does not serve, or a HEAD, which has no first byte to hurry.
	NoTail bool

	// tail lets a miss tail its fill (see mayTail). Deliver sets it; an
	// internal caller of deliver, which is no client checking the bytes,
	// never does.
	tail bool
}

// Delivery is how Deliver answers: either Body (close it) or Redirect.
type Delivery struct {
	Body io.ReadCloser
	// Hit reports whether art was already cached.
	Hit bool
	// Direct reports a direct-mode miss: Body is the upstream response,
	// checked as it is read, and a check that fails at its end fails the read.
	// Any other Body was checked whole before it was returned, unless Tail is
	// set: read from storage, or on a cache_first miss from the fill's local
	// copy of the file it committed.
	Direct bool
	// Tail reports a miss read from its fill's local copy while the fill
	// runs, for a client that checks the bytes against a digest it already
	// holds. A fill that does not commit fails the read before the last byte,
	// short of Info.Size.
	Tail bool
	// Offset is where Body starts in the object: DeliverOptions.Offset when
	// that was honoured, else 0 for the whole object.
	Offset int64
	// Info is the object's metadata when the store returned it with the read,
	// without a request of its own (storage.InfoReader), or what the commit
	// returned for a miss read from the fill's copy (no LastModified); the
	// zero value if not.
	Info storage.ObjectInfo
	// Redirect is set when the client should fetch from storage instead.
	Redirect *PresignedHit
	// HealthReported is set on a miss served by a fill whose upstream health
	// another request waiting on the same fill reports (see HealthReported).
	HealthReported bool
}

// infoOf is the metadata the store returned with rc, if it did.
func infoOf(rc io.ReadCloser) storage.ObjectInfo {
	info, _ := storage.InfoOf(rc)
	return info
}

// Deliver is the single entry point for serving a mirror artifact: it
// resolves art through governance (resolveHit) and either streams it or,
// where opts allow, answers with a presigned URL. A cache_first miss is
// populated first and may then redirect; a direct-mode miss always streams.
func (g *Gateway) Deliver(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions) (Delivery, error) {
	mode := g.tenantFetchMode(ctx, principal, art)
	if opts.Mode != nil && !g.fetchModePinned(ctx, principal.TenantID, art.Ecosystem) {
		mode = *opts.Mode
	}
	opts.tail = opts.Offset == 0 && !opts.NoTail
	return g.deliver(ctx, principal, art, adapter, mode, opts)
}

// fetchModePinned reports whether the organization fixes art's fetch mode, so
// a mode asked for by a lower layer is ignored. A lookup error counts as
// pinned (the tenant-resolved mode then falls back to cache_first); a resolver
// that cannot report the organization's settings counts as not pinned.
func (g *Gateway) fetchModePinned(ctx context.Context, tenantID, ecosystem string) bool {
	r, ok := g.Settings.(OrgSettingsResolver)
	if !ok {
		return false
	}
	org, err := r.OrgSettings(ctx, tenantID)
	if err != nil {
		return true
	}
	return OrgPinsFetchMode(org, ecosystem)
}

// presignForDelivery presigns key when opts ask for a redirect and the
// object qualifies. A presign failure falls back to streaming: the object is
// there, so the request can still be served.
func (g *Gateway) presignForDelivery(ctx context.Context, store storage.Store, key string, size int64, opts DeliverOptions) (PresignedHit, bool) {
	if !opts.Redirect || size < 0 || size < opts.MinBytes {
		return PresignedHit{}, false
	}
	presigner, ok := storage.PresignerOf(store)
	if !ok {
		return PresignedHit{}, false
	}
	p, err := presigner.PresignGet(ctx, key, opts.Presign)
	if err != nil {
		recordBestEffortError(ctx, err)
		return PresignedHit{}, false
	}
	return PresignedHit{Presigned: p, Key: key, Size: size}, true
}

// PresignKey presigns a hosted artifact's key, whose size the caller already
// knows from its database row (so no Stat is spent), when the tenant's store
// can presign; ok is false otherwise. Hosted reads run their own governance
// before calling this.
func (g *Gateway) PresignKey(ctx context.Context, principal auth.Principal, art registry.Artifact, size int64, opts storage.PresignOptions) (PresignedHit, bool, error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return PresignedHit{}, false, err
	}
	presigner, ok := storage.PresignerOf(store)
	if !ok {
		return PresignedHit{}, false, nil
	}
	key := storageKey(principal, art)
	p, err := presigner.PresignGet(ctx, key, opts)
	if err != nil {
		return PresignedHit{}, false, err
	}
	return PresignedHit{Presigned: p, Key: key, Size: size}, true, nil
}
