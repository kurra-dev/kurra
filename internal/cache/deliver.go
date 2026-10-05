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
	// Mode forces a fetch mode for a miss; nil uses the tenant's fetch_mode.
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
}

// Delivery is how Deliver answers: either Body (close it) or Redirect.
type Delivery struct {
	Body io.ReadCloser
	// Hit reports whether art was already cached.
	Hit bool
	// Redirect is set when the client should fetch from storage instead.
	Redirect *PresignedHit
}

// Deliver is the single entry point for serving a mirror artifact: it
// resolves art through governance (resolveHit) and either streams it or,
// where opts allow, answers with a presigned URL. A cache_first miss is
// populated first and may then redirect; a direct-mode miss always streams.
func (g *Gateway) Deliver(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, opts DeliverOptions) (Delivery, error) {
	mode := g.tenantFetchMode(ctx, principal, art)
	if opts.Mode != nil {
		mode = *opts.Mode
	}
	return g.deliver(ctx, principal, art, adapter, mode, opts)
}

// presignForDelivery presigns key when opts ask for a redirect and the
// object qualifies. A presign failure falls back to streaming: the object is
// there, so the request can still be served.
func (g *Gateway) presignForDelivery(ctx context.Context, store storage.Store, key string, size int64, opts DeliverOptions) (PresignedHit, bool) {
	if !opts.Redirect || size < 0 || size < opts.MinBytes {
		return PresignedHit{}, false
	}
	presigner, ok := store.(storage.Presigner)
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
	presigner, ok := store.(storage.Presigner)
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
