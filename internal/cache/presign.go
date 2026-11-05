package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/storage"
)

// Hit is a cached artifact that passed governance.
type Hit struct {
	Key   string
	Store storage.Store
	// Size is the object's size, or -1 when the store cannot report it
	// without reading the object.
	Size int64
	// LastModified is the object's modification time, zero when the store
	// did not report it.
	LastModified time.Time
}

// resolveHit is the one place a cached artifact is found and cleared for
// serving, whatever happens next (streamed, redirected or answered from
// metadata). On a hit it records the cache result, runs the reputation and
// blocklist gates, and records the access cache pruning selects by. On a miss
// it records nothing and returns found false with the key and store filled
// in. A governance denial is returned as the gate's error. adapter lets the
// minimum release age gate read a publish time; a caller that has none
// (nil) is not age-checked.
func (g *Gateway) resolveHit(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (Hit, bool, error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return Hit{}, false, err
	}
	key := storageKey(principal, art)
	info, found, err := statInfo(ctx, store, key)
	if err != nil {
		return Hit{}, false, storageFailure("check", err)
	}
	hit := Hit{Key: key, Store: store, Size: info.Size, LastModified: info.LastModified}
	if !found {
		return hit, false, nil
	}
	if err := g.clearHit(ctx, principal, art, key, adapter); err != nil {
		return Hit{}, false, err
	}
	return hit, true, nil
}

// clearHit is what a found object goes through before it is served: the hit is
// counted, the controls run, and the access is recorded. The upstream checks
// the controls make take the hit lane, never waiting behind misses.
func (g *Gateway) clearHit(ctx context.Context, principal auth.Principal, art registry.Artifact, key string, adapter registry.Adapter) error {
	recordCacheResult(ctx, g, principal.TenantID, art.Ecosystem, true)
	if err := g.clearToServe(withHitLane(ctx), principal, art, key, adapter); err != nil {
		return err
	}
	if g.Catalog != nil {
		if err := g.Catalog.RecordAccess(ctx, key); err != nil {
			recordBestEffortError(ctx, err)
		}
	}
	return nil
}

// statKey reports whether key exists and its size, in one request: Stat where
// the store has it, else Exists with an unknown size (-1).
func statKey(ctx context.Context, store storage.Store, key string) (int64, bool, error) {
	info, found, err := statInfo(ctx, store, key)
	return info.Size, found, err
}

// statInfo is statKey with the rest of the object's metadata: its Size is -1
// when the store can only say that the object exists.
func statInfo(ctx context.Context, store storage.Store, key string) (storage.ObjectInfo, bool, error) {
	if st, ok := store.(storage.Stater); ok {
		info, err := st.Stat(ctx, key)
		if errors.Is(err, storage.ErrNotFound) {
			return storage.ObjectInfo{Size: -1}, false, nil
		}
		if err != nil {
			return storage.ObjectInfo{Size: -1}, false, err
		}
		return info, true, nil
	}
	exists, err := store.Exists(ctx, key)
	return storage.ObjectInfo{Size: -1}, exists, err
}

// openFrom opens key from offset on where the store can read from one, and
// reports the offset the body really starts at: 0 when it opened the whole
// object, as it does for offset 0 and for a store that cannot.
func openFrom(ctx context.Context, store storage.Store, key string, offset int64) (io.ReadCloser, int64, error) {
	if rg, ok := store.(storage.RangeGetter); ok && offset > 0 {
		rc, err := rg.GetRange(ctx, key, offset)
		return rc, offset, err
	}
	rc, err := store.Get(ctx, key)
	return rc, 0, err
}

// CachedInfo is the metadata of art's cached object, read from storage alone:
// found is false on a miss and Size is -1 when the store cannot report one. It
// runs none of the controls and records no access, so it is for a caller that
// goes on to Deliver (which does), to choose what to ask for.
func (g *Gateway) CachedInfo(ctx context.Context, principal auth.Principal, art registry.Artifact) (info storage.ObjectInfo, found bool, err error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return storage.ObjectInfo{Size: -1}, false, err
	}
	return statInfo(ctx, store, storageKey(principal, art))
}

// StatHit is resolveHit for a caller that only needs the size, such as a
// HEAD: found is false on a miss, and a governance denial is its error. It is
// held to the same controls as the GET, so a HEAD never says 200 for an
// object the GET would refuse.
func (g *Gateway) StatHit(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (size int64, found bool, err error) {
	hit, found, err := g.resolveHit(ctx, principal, art, adapter)
	return hit.Size, found, err
}

// PresignedHit is a presigned URL for a cached artifact.
type PresignedHit struct {
	storage.Presigned
	Key  string
	Size int64
}

// PresignGet presigns art when it is cached and the tenant's store can
// presign; ok is false otherwise, telling the caller to fetch as usual. It
// runs resolveHit first, so governance and the access record always happen
// before a URL is minted, and a governance denial is returned as an error
// exactly as FetchWithAdapter would return it. It does not populate on a miss.
func (g *Gateway) PresignGet(ctx context.Context, principal auth.Principal, art registry.Artifact, opts storage.PresignOptions) (PresignedHit, bool, error) {
	return g.PresignGetWithAdapter(ctx, principal, art, nil, opts)
}

// PresignGetWithAdapter is PresignGet that also applies the minimum release
// age gate, which needs the artifact's adapter to read a publish time. A URL
// to a cached object is a download, so a caller that can say which adapter
// fetched the object should use this.
func (g *Gateway) PresignGetWithAdapter(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, opts storage.PresignOptions) (PresignedHit, bool, error) {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return PresignedHit{}, false, err
	}
	presigner, ok := storage.PresignerOf(store)
	if !ok {
		return PresignedHit{}, false, nil
	}
	hit, found, err := g.resolveHit(ctx, principal, art, adapter)
	if err != nil || !found {
		return PresignedHit{}, false, err
	}
	p, err := presigner.PresignGet(ctx, hit.Key, opts)
	if err != nil {
		return PresignedHit{}, false, fmt.Errorf("cache: presign: %w", err)
	}
	return PresignedHit{Presigned: p, Key: hit.Key, Size: hit.Size}, true, nil
}

// OpenHit opens art for reading when it is cached and passes the same gates
// PresignGetWithAdapter runs, for a caller that serves the bytes itself
// because the tenant's clients cannot reach the store. found is false on a miss
// and a governance denial is returned as an error, as PresignGetWithAdapter
// returns it. The body is the caller's to close; size is -1 when the store
// could not say.
func (g *Gateway) OpenHit(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (body io.ReadCloser, size int64, found bool, err error) {
	hit, found, err := g.resolveHit(ctx, principal, art, adapter)
	if err != nil || !found {
		return nil, -1, false, err
	}
	rc, err := hit.Store.Get(ctx, hit.Key)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, -1, false, nil
	}
	if err != nil {
		return nil, -1, false, fmt.Errorf("cache: open: %w", err)
	}
	// The read's own size describes the bytes about to be sent; the earlier
	// look at the object may predate a replacement.
	size = hit.Size
	if info, ok := storage.InfoOf(rc); ok && info.Size > 0 {
		size = info.Size
	}
	return rc, size, true, nil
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
// bypassing the upstream-fetch path — used by hosted registries, which have
// no real upstream to fall back to on a miss. Returns storage.ErrNotFound
// on a miss, unlike FetchWithAdapter, which has no "not found"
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

// DeleteDirect removes art from principal's tenant's storage and drops its
// catalog row, so the catalog does not list an object that is gone. It serves
// a hosted purge and the cleanup of a refused upload.
func (g *Gateway) DeleteDirect(ctx context.Context, principal auth.Principal, art registry.Artifact) error {
	store, err := g.storageFor(ctx, principal.TenantID)
	if err != nil {
		return err
	}
	key := storageKey(principal, art)
	if err := store.Delete(ctx, key); err != nil {
		return err
	}
	g.ForgetHostedKey(ctx, principal.TenantID, key)
	return nil
}
