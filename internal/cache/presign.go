package cache

import (
	"context"
	"io"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// PresignGet returns a presigned GET URL for art if it is already cached
// under principal's tenant AND that tenant's resolved store supports
// presigning — ok is false otherwise (the resolved backend doesn't
// implement storage.Presigner, or art isn't cached yet), telling the
// caller to fall back to Fetch/FetchWithMode as usual. err is non-nil
// only for a real failure — including ErrBucketNotConfigured, which the
// caller must not treat as "fall back", since Fetch/FetchWithMode will
// hit the same error. Deliberately does not populate on a miss — see
// internal/api/oci.go's blob GET handler.
func (g *Gateway) PresignGet(ctx context.Context, principal auth.Principal, art registry.Artifact, ttl time.Duration) (url string, ok bool, err error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return "", false, err
	}
	presigner, ok := store.(storage.Presigner)
	if !ok {
		return "", false, nil
	}

	key := storageKey(principal, art)
	exists, err := store.Exists(ctx, key)
	if err != nil || !exists {
		return "", false, err
	}

	u, err := presigner.PresignGet(ctx, key, ttl)
	return u, err == nil, err
}

// PresignPut is PresignGet's counterpart for a direct-to-bucket upload —
// see internal/api/oci.go's blob-upload finalize handler. Does not check
// whether art already exists: blobs are content-addressed, so an
// overwrite is a no-op in practice.
func (g *Gateway) PresignPut(ctx context.Context, principal auth.Principal, art registry.Artifact, ttl time.Duration, sha256Hex string) (url string, ok bool, err error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return "", false, err
	}
	presigner, ok := store.(storage.Presigner)
	if !ok {
		return "", false, nil
	}

	u, err := presigner.PresignPut(ctx, storageKey(principal, art), ttl, sha256Hex)
	return u, err == nil, err
}

// PutDirect writes r to storage under art's key for principal's tenant,
// bypassing the upstream-fetch path — used when the resolved store can't
// presign and kurra must accept an upload body itself.
func (g *Gateway) PutDirect(ctx context.Context, principal auth.Principal, art registry.Artifact, r io.Reader) (int64, error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return 0, err
	}
	key := storageKey(principal, art)

	n, err := store.Put(ctx, key, r)
	if err != nil {
		_ = store.Delete(ctx, key) // best-effort: don't leave a truncated entry behind
	}
	return n, err
}

// GetDirect opens art for reading from principal's tenant's storage,
// bypassing the upstream-fetch path — used by a virtual Helm registry
// (enterprise/helmvirtual/oci.go, enterprise/helmvirtual/classic.go), which has
// no real upstream to fall back to on a miss. Returns storage.ErrNotFound
// on a miss, unlike FetchWithAdapterAndMode, which has no "not found"
// mapping (see internal/api/gateway.go's handleFetchError) since a
// mirror's adapter always assumes a real upstream to fall back to.
func (g *Gateway) GetDirect(ctx context.Context, principal auth.Principal, art registry.Artifact) (io.ReadCloser, error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return nil, err
	}
	return store.Get(ctx, storageKey(principal, art))
}

// ExistsDirect reports whether art is already in principal's tenant's
// storage — used by the manifest-PUT handler to verify referenced blobs
// exist before accepting a manifest.
func (g *Gateway) ExistsDirect(ctx context.Context, principal auth.Principal, art registry.Artifact) (bool, error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return false, err
	}
	return store.Exists(ctx, storageKey(principal, art))
}

// DeleteDirect removes art from principal's tenant's storage —
// best-effort cleanup after a failed direct upload (mirrors populate's
// own pattern).
func (g *Gateway) DeleteDirect(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return err
	}
	return store.Delete(ctx, storageKey(principal, art))
}
