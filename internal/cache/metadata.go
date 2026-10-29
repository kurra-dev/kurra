package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/netguard"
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
// Concurrent identical requests (same principal+art) are coalesced via
// metaGroup: the whole response is read into memory here anyway, so unlike
// the storage-miss path's inflight group, there's no streaming-to-disk
// hazard to avoid, and every coalesced caller needs the same fetched body
// back, not just to know the fetch succeeded — see singleflightDoValue.
// Runs on context.WithoutCancel(ctx) once past this point, same
// reasoning as populate: it may be serving several coalesced callers at
// once, so one of them disconnecting shouldn't abort it for the rest —
// but its span still nests as a real child of the triggering request's
// span (same trace ID), since WithoutCancel keeps ctx's trace context.
func (g *Gateway) FetchMetadataLive(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (statusCode int, body []byte, contentType string, err error) {
	res, err := g.FetchMetadataLiveStale(ctx, principal, art, adapter)
	if err != nil {
		return 0, nil, "", err
	}
	return res.StatusCode, res.Body, res.ContentType, nil
}

// MetadataResponse is FetchMetadataLiveStale's result. Stale is true when
// upstream was failing and Body is the last good copy for this tenant,
// Age old (RFC 9111 stale-if-error).
type MetadataResponse struct {
	StatusCode  int
	Body        []byte
	ContentType string
	// Link is the Link header of a paginated listing, when the adapter
	// reported one.
	Link  string
	Stale bool
	Age   time.Duration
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
	return g.fetchMetadataLive(ctx, principal, art, adapter, false)
}

// FetchMetadataLiveThrottled is FetchMetadataLiveStale for an upstream that
// throttles: it honours the same per-upstream backoff window as an artifact
// fetch. An upstream answer of 429 or 503 (the adapter reports it as a
// *registry.ErrUpstreamStatus carrying Retry-After) opens the window, and
// while it is open the upstream is not contacted: a stale copy is served when
// there is one, otherwise the error is an *ErrUpstreamBackoff. A later
// answer from the upstream closes the window.
func (g *Gateway) FetchMetadataLiveThrottled(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (MetadataResponse, error) {
	return g.fetchMetadataLive(ctx, principal, art, adapter, true)
}

func (g *Gateway) fetchMetadataLive(ctx context.Context, principal auth.Principal, art registry.Artifact, adapter registry.Adapter, throttled bool) (MetadataResponse, error) {
	// See fetchMode's identical comment: this is FetchMetadataLive's own
	// adapter-touching entry point, not funneled through fetchMode, so it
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
	bgCtx := context.WithoutCancel(ctx)

	res, err := singleflightDoValue(ctx, g.metaGroup, key, func() (metaRes metaFetchResult, err error) {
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

		cached, hasCached := g.metaCache.get(key)
		etag := ""
		if hasCached {
			etag = cached.etag
		}

		call := UpstreamCall{Principal: principal, Artifact: art, Adapter: adapter, Kind: UpstreamMetadata, Throttled: throttled}
		fetched, err := CallUpstream(ctx, g, call, func(ctx context.Context, cred *registry.Credential) (registry.MetadataResult, error) {
			return metaAdapter.FetchMetadata(ctx, art, cred, etag)
		})
		if err != nil {
			// An upstream that asked to be left alone, or whose quota is
			// known to be spent, is not asked again for a document the last
			// good copy can answer.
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
				g.metaCache.set(key, cached)
				return metaFetchResult{statusCode: http.StatusOK, body: cached.body, contentType: cached.contentType, link: cached.link}, nil
			}
			// Upstream shouldn't 304 an unconditional request, but if it
			// does and there's nothing cached to fall back to, treat it
			// as an empty 200 rather than losing the response entirely.
			return metaFetchResult{statusCode: http.StatusOK}, nil
		}

		// Cached even without an ETag: it is the stale-if-error copy.
		if fetched.StatusCode == http.StatusOK {
			g.metaCache.set(key, cachedMetadata{etag: fetched.ETag, body: fetched.Body, contentType: fetched.ContentType, link: fetched.Link, fetchedAt: time.Now()})
		}
		return metaFetchResult{statusCode: fetched.StatusCode, body: fetched.Body, contentType: fetched.ContentType, link: fetched.Link}, nil
	})
	if err != nil {
		return MetadataResponse{}, err
	}
	return MetadataResponse{StatusCode: res.statusCode, Body: res.body, ContentType: res.contentType, Link: res.link, Stale: res.stale, Age: res.age}, nil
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
// dials, DNS errors, timeouts, truncated reads.
func staleTransportErr(err error) bool {
	var opErr *net.OpError
	var dnsErr *net.DNSError
	return errors.As(err, &opErr) || errors.As(err, &dnsErr) ||
		errors.Is(err, context.DeadlineExceeded) ||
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
