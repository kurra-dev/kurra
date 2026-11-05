package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/registry"
)

// MetadataCached reports whether this gateway still holds the last
// live-proxied metadata document it fetched for art in the tenant's name. It
// is a record that the upstream served the name, kept in memory only.
func (g *Gateway) MetadataCached(principal auth.Principal, art registry.Artifact) bool {
	_, ok := g.metaCache.get(principal.TenantID + ":" + art.CacheKey())
	return ok
}

// CachedMetadataDoc is a live-proxied metadata document this gateway still
// holds in memory.
type CachedMetadataDoc struct {
	// Path is the artifact path the document was fetched for, relative to
	// the prefix it was found under.
	Path string
	Body []byte
}

// CachedMetadataUnder returns up to limit of the metadata documents this
// gateway still holds in memory for the tenant whose artifact cache key starts
// with keyPrefix (a registry's "<ecosystem>/<registry id>/"), most recently
// used first. Like MetadataCached it is a record of what clients fetched, kept
// in memory only.
func (g *Gateway) CachedMetadataUnder(principal auth.Principal, keyPrefix string, limit int) []CachedMetadataDoc {
	tenantPrefix := principal.TenantID + ":" + keyPrefix
	found := g.metaCache.withPrefix(tenantPrefix, limit)
	docs := make([]CachedMetadataDoc, 0, len(found))
	for key, v := range found {
		docs = append(docs, CachedMetadataDoc{Path: strings.TrimPrefix(key, tenantPrefix), Body: v.body})
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].Path < docs[j].Path })
	return docs
}

// FetchMetadataLive fetches art's metadata document straight from adapter
// — rate-limited against the upstream's metadata budget (UpstreamMetadata)
// and credentialed the same way as a cache miss (see ResolveCredential) — but never touches
// storage: for ecosystems whose metadata document is a live proxy rather
// than a cached artifact because it's mutable upstream state (npm's
// package doc — see the architecture doc's "Metadata is proxied live"
// decision and docs/npm/README.md). Returns the same status code, body,
// and content type the caller should relay: upstream's own on a fresh 200
// (or a non-200, relayed as-is), or a synthesized 200 with the last
// body+content-type FetchMetadataLive cached for this key when upstream
// confirms a 304. contentType is "" when adapter's FetchMetadata didn't
// report one (or none is cached yet on a 304 with nothing to fall back to)
// — callers with a fixed, known content type for their document (npm,
// PyPI) can ignore it; callers relaying whatever upstream actually sent
// (Maven, Cargo, the Go proxy) need it.
//
// A copy fetched within its freshness lifetime (WithMetadataFreshness, or
// the upstream's shorter Cache-Control) is returned without asking the
// upstream. A copy past it but within the stale-while-revalidate window is
// returned too, while one background request revalidates it. Anything older
// is revalidated in the foreground, as below.
//
// Concurrent identical requests (same principal+art) are coalesced via
// metaGroup: the whole response is read into memory here anyway, so unlike
// the storage-miss path's inflight group, there's no streaming-to-disk
// hazard to avoid, and every coalesced caller needs the same fetched body
// back, not just to know the fetch succeeded — see singleflightDoValue.
// The fetch runs on the gateway's goroutines with ctx's values but not its
// cancellation, same reasoning as populate: it may be serving several
// coalesced callers at once, so one of them disconnecting shouldn't abort it
// for the rest, and none of them is held by it — but its span still nests as
// a real child of the triggering request's span (same trace ID).
func (g *Gateway) FetchMetadataLive(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (statusCode int, body []byte, contentType string, err error) {
	res, err := g.FetchMetadataLiveStale(ctx, principal, art, adapter)
	if err != nil {
		return 0, nil, "", err
	}
	return res.StatusCode, res.Body, res.ContentType, nil
}

// MetadataResponse is FetchMetadataLiveStale's result. Stale is true when
// upstream was failing and Body is the last good copy for this tenant,
// Age old (RFC 9111 stale-if-error). Otherwise Source says whether the
// upstream answered this request or the copy in memory, Age old, did.
type MetadataResponse struct {
	StatusCode  int
	Body        []byte
	ContentType string
	// Link is the Link header of a paginated listing, when the adapter
	// reported one.
	Link   string
	Stale  bool
	Source MetadataSource
	Age    time.Duration
	// Confirmed is true when the upstream only confirmed, without sending it,
	// that a tag still names Body, which this tenant's cache held
	// (registry.TagAdapter).
	Confirmed bool
}

// FetchMetadataLiveStale is FetchMetadataLive plus stale-if-error: when
// the upstream connection fails, times out, or answers 429/5xx and this
// tenant+artifact has a body older fetches left in metaCache no older than
// the stale TTL (WithMetadataStaleTTL, default defaultMetadataStaleTTL),
// that body is returned as a 200 with Stale set instead of the failure.
// Never stale for a 4xx: 404/410/401/403 drop the cached copy (the
// content was removed or access revoked). The key is tenant-scoped, so a
// copy never crosses tenants. Callers run their reputation/deny gate
// before this, so a denied name never reaches here. Handlers that want
// the RFC 9111 headers use SetStaleHeaders in internal/api.
func (g *Gateway) FetchMetadataLiveStale(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (MetadataResponse, error) {
	return g.fetchMetadataLive(ctx, principal, art, adapter, liveFetch{})
}

// FetchMetadataLiveThrottled is FetchMetadataLiveStale for an upstream that
// throttles: it honours the same per-upstream backoff window as an artifact
// fetch. An upstream answer of 429 or 503 (the adapter reports it as a
// *registry.ErrUpstreamStatus carrying Retry-After) opens the window, and
// while it is open the upstream is not contacted: a stale copy is served when
// there is one, otherwise the error is an *ErrUpstreamBackoff. A later
// answer from the upstream closes the window.
func (g *Gateway) FetchMetadataLiveThrottled(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (MetadataResponse, error) {
	return g.fetchMetadataLive(ctx, principal, art, adapter, liveFetch{throttled: true})
}

// fetchMetadataRevalidated is FetchMetadataLiveThrottled that asks the
// upstream even when the copy in memory is fresh.
func (g *Gateway) fetchMetadataRevalidated(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (MetadataResponse, error) {
	return g.fetchMetadataLive(ctx, principal, art, adapter, liveFetch{throttled: true, revalidate: true})
}

// FetchMetadataLiveHead is FetchMetadataLiveThrottled for a client's HEAD of a
// document named by a tag (registry.TagAdapter): the upstream is asked only
// for the tag's digest, even with no copy in memory, and the document comes
// from this tenant's cache when it holds the digest's. Only when it does not
// is the document fetched.
func (g *Gateway) FetchMetadataLiveHead(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (MetadataResponse, error) {
	return g.fetchMetadataLive(ctx, principal, art, adapter, liveFetch{throttled: true, resolve: true})
}

// liveFetch is how fetchMetadataLive asks: throttled honours the upstream's
// backoff window; revalidate asks even while the copy in memory is fresh;
// resolve resolves a tag first even with no copy in memory.
type liveFetch struct {
	throttled, revalidate, resolve bool
}

func (g *Gateway) fetchMetadataLive(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, mode liveFetch) (MetadataResponse, error) {
	// See deliver's identical comment: this is FetchMetadataLive's own
	// adapter-touching entry point, not funneled through deliver, so it
	// needs the same org tag applied independently.
	ctx = netguard.ContextWithOrgID(ctx, principal.OrganizationID)
	if err := g.checkEcosystemEnabled(ctx, principal, art); err != nil {
		return MetadataResponse{}, err
	}
	g.markEcosystemActive(art.Ecosystem)
	metaAdapter, ok := adapter.(registry.MetadataAdapter)
	if !ok {
		return MetadataResponse{}, fmt.Errorf("cache: adapter %s does not support live metadata fetch", adapter.Name())
	}

	key := principal.TenantID + ":" + art.CacheKey()
	tags, _ := adapter.(registry.TagAdapter)
	if tags != nil && !tags.IsTag(art) {
		tags = nil
	}

	// fetch asks the upstream, conditionally when a copy is held, and updates
	// or drops the copy by the answer; a tag's document is resolved to its
	// digest first, and fetched only when this tenant does not hold that
	// digest's. It runs inside metaGroup, for this request or for a background
	// revalidation.
	fetch := func(bgCtx context.Context) (metaRes metaFetchResult, err error) {
		ctx, span := g.tracer.Start(bgCtx, "cache.fetch_metadata_live", trace.WithAttributes(
			attribute.String("ecosystem", art.Ecosystem),
			attribute.String("tenant_id", principal.TenantID),
		))
		defer func() {
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, err.Error())
			}
			span.End()
		}()

		epoch, resolved := registries.EpochFromContext(bgCtx)
		cached, hasCached := g.metaCache.get(key)
		etag := ""
		if hasCached {
			etag = cached.etag
		}

		call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Kind: UpstreamMetadata, Throttled: mode.throttled}
		// A tag's document is revalidated by asking for its digest, which a
		// registry that meters pulls does not count as one, rather than by a
		// conditional GET, which it may; a GET it still needs is unconditional.
		if tags != nil && (hasCached || mode.resolve) {
			digest, err := CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (string, error) {
				d, _, err := tags.ResolveTag(ctx, art, cred)
				return d, err
			})
			if err != nil {
				return g.metadataFailed(ctx, key, art, cached, hasCached, err)
			}
			if res, ok := g.heldManifest(ctx, principal, art, tags, digest, cached, hasCached); ok {
				fresh, swr := metadataLifetime(g.metaFresh, g.metaSWR, registry.MetadataResult{})
				g.metaCache.setResolved(epoch, resolved, key, cachedMetadata{body: res.body, contentType: res.contentType, link: res.link,
					registryID: art.RegistryID, fetchedAt: time.Now(), fresh: fresh, swr: swr})
				return res, nil
			}
			etag = ""
		}
		fetched, err := CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (registry.MetadataResult, error) {
			return metaAdapter.FetchMetadata(ctx, art, cred, etag)
		})
		if err != nil {
			return g.metadataFailed(ctx, key, art, cached, hasCached, err)
		}

		if staleStatus(fetched.StatusCode) {
			if r, ok := g.serveStale(ctx, key, art, cached, hasCached, fetched.StatusCode, nil); ok {
				return r, nil
			}
		} else if goneStatus(fetched.StatusCode) {
			g.metaCache.delete(key)
		}

		if fetched.NotModified {
			if hasCached {
				cached.fetchedAt = time.Now()
				// A 304 without caching headers leaves the copy's lifetime
				// as it was.
				if fetched.CacheControl != "" || fetched.Age != "" || fetched.RevalidateEveryRequest {
					cached.fresh, cached.swr = metadataLifetime(g.metaFresh, g.metaSWR, fetched)
				}
				g.metaCache.setResolved(epoch, resolved, key, cached)
				return metaFetchResult{statusCode: http.StatusOK, body: cached.body, contentType: cached.contentType, link: cached.link}, nil
			}
			// Upstream shouldn't 304 an unconditional request, but if it
			// does and there's nothing cached to fall back to, treat it
			// as an empty 200 rather than losing the response entirely.
			return metaFetchResult{statusCode: http.StatusOK}, nil
		}

		// Cached even without an ETag: it is the stale-if-error copy.
		if fetched.StatusCode == http.StatusOK {
			fresh, swr := metadataLifetime(g.metaFresh, g.metaSWR, fetched)
			g.metaCache.setResolved(epoch, resolved, key, cachedMetadata{etag: fetched.ETag, body: fetched.Body, contentType: fetched.ContentType, link: fetched.Link,
				registryID: art.RegistryID, fetchedAt: time.Now(), fresh: fresh, swr: swr})
		}
		return metaFetchResult{statusCode: fetched.StatusCode, body: fetched.Body, contentType: fetched.ContentType, link: fetched.Link}, nil
	}

	if !mode.revalidate {
		if res, ok := g.metadataFromMemory(ctx, key, art.RegistryID, art.Ecosystem, fetch); ok {
			g.recordMetadataResult(ctx, principal.TenantID, art.Ecosystem, res.Source.String())
			return res, nil
		}
	}

	var res metaFetchResult
	var err error
	floor := g.metaCache.floor(art.RegistryID)
	if epoch, resolved := registries.EpochFromContext(ctx); resolved && epoch < floor {
		// Resolved before the registry's upstream changed: answered alone,
		// neither shared with nor kept for anyone else.
		res, err = fetch(context.WithoutCancel(ctx))
	} else {
		res, err = singleflightDoValue(ctx, g.metaGroup, metaFlightKey(key, floor), fetch)
	}
	if err != nil {
		g.recordMetadataResult(ctx, principal.TenantID, art.Ecosystem, "error")
		return MetadataResponse{}, err
	}
	result := MetadataUpstream.String()
	if res.stale {
		result = "stale"
	}
	g.recordMetadataResult(ctx, principal.TenantID, art.Ecosystem, result)
	return MetadataResponse{StatusCode: res.statusCode, Body: res.body, ContentType: res.contentType, Link: res.link, Stale: res.stale, Age: res.age, Confirmed: res.confirmed}, nil
}

// metadataFailed answers a live metadata fetch of key whose upstream request
// failed with err: an upstream that asked to be left alone, or whose quota is
// known to be spent, is not asked again for a document the last good copy can
// answer.
func (g *Gateway) metadataFailed(ctx context.Context, key string, art registry.Artifact, cached cachedMetadata, hasCached bool, err error) (metaFetchResult, error) {
	var backoff *ErrUpstreamBackoff
	var quotaErr *ErrUpstreamQuotaExhausted
	var busy *ErrUpstreamBusy
	switch {
	case errors.As(err, &busy):
		if r, ok := g.serveStale(ctx, key, art, cached, hasCached, http.StatusTooManyRequests, err); ok {
			return r, nil
		}
		return metaFetchResult{}, err
	case errors.As(err, &backoff):
		if r, ok := g.serveStale(ctx, key, art, cached, hasCached, backoff.StatusCode, err); ok {
			return r, nil
		}
		return metaFetchResult{}, err
	case errors.As(err, &quotaErr):
		if r, ok := g.serveStale(ctx, key, art, cached, hasCached, http.StatusTooManyRequests, err); ok {
			return r, nil
		}
		return metaFetchResult{}, err
	}
	var st *registry.ErrUpstreamStatus
	if errors.As(err, &st) {
		if staleStatus(st.StatusCode) {
			if r, ok := g.serveStale(ctx, key, art, cached, hasCached, st.StatusCode, err); ok {
				return r, nil
			}
		} else if goneStatus(st.StatusCode) {
			g.metaCache.delete(key)
		}
	} else if staleTransportErr(err) {
		if r, ok := g.serveStale(ctx, key, art, cached, hasCached, 0, err); ok {
			return r, nil
		}
	}
	return metaFetchResult{}, fmt.Errorf("cache: fetch metadata: %w", err)
}

// heldManifest is the document digest names, when this tenant holds it: the
// copy in memory, or the one in storage under the digest, read back and
// checked against it. ok is false when neither holds it, and the document is
// fetched.
func (g *Gateway) heldManifest(ctx context.Context, principal auth.Principal, art registry.Artifact, tags registry.TagAdapter, digest string, cached cachedMetadata, hasCached bool) (metaFetchResult, bool) {
	if digest == "" {
		return metaFetchResult{}, false
	}
	if hasCached && sha256Of(cached.body) == digest {
		return metaFetchResult{statusCode: http.StatusOK, body: cached.body, contentType: cached.contentType, link: cached.link, confirmed: true}, true
	}
	rc, err := g.GetDirect(ctx, principal, tags.ByDigest(art, digest))
	if err != nil {
		return metaFetchResult{}, false
	}
	defer func() { _ = rc.Close() }()
	body, err := registry.ReadAllBounded(rc, -1, maxHeldManifestBytes)
	if err != nil || sha256Of(body) != digest {
		return metaFetchResult{}, false
	}
	return metaFetchResult{statusCode: http.StatusOK, body: body, confirmed: true}, true
}

// maxHeldManifestBytes bounds a manifest read back from storage: the
// distribution spec's ceiling.
const maxHeldManifestBytes = 4 << 20

func sha256Of(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// metaFlightKey is the key metadata fetches of key are coalesced under, given
// its registry's floor: a request made after the registry's upstream changed
// does not join a fetch started before, which may be asking the old upstream.
func metaFlightKey(key string, floor uint64) string {
	if floor == 0 {
		return key
	}
	return key + "\x00" + strconv.FormatUint(floor, 10)
}

// InvalidateRegistryMetadata drops the metadata documents this gateway holds
// for one mirror registry of a tenant after its upstream URL or credential
// changed, so the next request asks the new upstream. resolvedBefore is the
// registries.Resolver epoch after the registry's resolutions were dropped: a
// request resolved earlier (see registries.EpochFromContext) may hold the old
// upstream, so what it fetches is neither kept nor shared. An empty
// registryID does this for every registry.
func (g *Gateway) InvalidateRegistryMetadata(tenantID, registryID string, resolvedBefore uint64) {
	g.metaCache.dropRegistry(tenantID, registryID, resolvedBefore)
}

// metadataFromMemory answers from the copy in memory when it is within its
// freshness lifetime, or within the stale-while-revalidate window after it,
// in which case fetch runs once in the background to revalidate it.
func (g *Gateway) metadataFromMemory(ctx context.Context, key, registryID, ecosystem string, fetch func(context.Context) (metaFetchResult, error)) (MetadataResponse, bool) {
	cached, ok := g.metaCache.get(key)
	if !ok {
		return MetadataResponse{}, false
	}
	age := time.Since(cached.fetchedAt)
	source := MetadataFresh
	if age >= cached.fresh {
		if age >= cached.fresh+cached.swr {
			return MetadataResponse{}, false
		}
		source = MetadataRevalidating
		g.revalidateMetadata(ctx, key, registryID, ecosystem, fetch)
	}
	return MetadataResponse{StatusCode: http.StatusOK, Body: cached.body, ContentType: cached.contentType, Link: cached.link, Source: source, Age: age}, true
}

// metaFetchResult is FetchMetadataLive's singleflight-coalesced value —
// see its doc comment.
type metaFetchResult struct {
	statusCode  int
	body        []byte
	contentType string
	link        string
	stale       bool
	age         time.Duration
	confirmed   bool
}

// defaultMetadataStaleTTL is how old a last-good metadata copy may be and
// still be served when upstream is failing (WithMetadataStaleTTL).
const defaultMetadataStaleTTL = 24 * time.Hour

// WithMetadataStaleTTL sets the maximum age of a metadata copy served
// stale-if-error during an upstream outage. Zero uses
// defaultMetadataStaleTTL (24h); negative disables stale-serve.
func WithMetadataStaleTTL(d time.Duration) Option {
	return func(g *Gateway) {
		g.metaStaleTTL = d
	}
}

// staleStatus reports upstream statuses that mean "upstream is unwell":
// 429 and every 5xx.
func staleStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

// goneStatus reports statuses meaning the document was removed or access
// revoked; any cached copy must not be served afterwards.
func goneStatus(code int) bool {
	return code == http.StatusNotFound || code == http.StatusGone ||
		code == http.StatusUnauthorized || code == http.StatusForbidden
}

// staleTransportErr reports connection-level failures: refused/reset
// dials, DNS errors, timeouts, truncated or stalled reads.
func staleTransportErr(err error) bool {
	var opErr *net.OpError
	var dnsErr *net.DNSError
	return errors.As(err, &opErr) || errors.As(err, &dnsErr) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUpstreamStalled) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// serveStale returns the last good copy for key when one exists within
// the stale TTL, logging why upstream was bypassed.
func (g *Gateway) serveStale(ctx context.Context, key string, art registry.Artifact, cached cachedMetadata, hasCached bool, status int, cause error) (metaFetchResult, bool) {
	ttl := g.metaStaleTTL
	if ttl == 0 {
		ttl = defaultMetadataStaleTTL
	}
	if ttl < 0 || !hasCached || cached.fetchedAt.IsZero() {
		return metaFetchResult{}, false
	}
	age := time.Since(cached.fetchedAt)
	if age > ttl {
		g.metaCache.delete(key)
		return metaFetchResult{}, false
	}
	slog.WarnContext(ctx, "upstream metadata unavailable, serving stale copy",
		"ecosystem", art.Ecosystem, "name", art.Name, "upstream_status", status, "age", age.Round(time.Second), "err", cause)
	return metaFetchResult{statusCode: http.StatusOK, body: cached.body, contentType: cached.contentType, link: cached.link, stale: true, age: age}, true
}
