package cache

import (
	"context"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/kurra-dev/kurra/internal/registry"
)

// metadataRevalidateTimeout bounds one background revalidation.
const metadataRevalidateTimeout = 30 * time.Second

// WithMetadataFreshness sets how long a live metadata document fetched from
// the upstream is served from memory without asking again (fresh), and how
// much longer an older copy is still served while one background request
// revalidates it (staleWhileRevalidate). An upstream Cache-Control can
// shorten both, never lengthen them. fresh <= 0 revalidates every request,
// which is also what a Gateway without this option does;
// staleWhileRevalidate <= 0 makes a request past fresh wait for the
// revalidation. The server's defaults are in internal/config.
func WithMetadataFreshness(fresh, staleWhileRevalidate time.Duration) Option {
	return func(g *Gateway) {
		g.metaFresh = max(fresh, 0)
		g.metaSWR = max(staleWhileRevalidate, 0)
	}
}

// WithStopContext ends the Gateway's own background work when ctx ends: no
// background revalidation starts after that, and running ones are cancelled.
func WithStopContext(ctx context.Context) Option {
	return func(g *Gateway) {
		if ctx != nil {
			g.stopCtx = ctx
		}
	}
}

// MetadataSource says where a live metadata response came from.
type MetadataSource uint8

const (
	// MetadataUpstream is an answer the upstream gave this request: a 200,
	// or a 304 confirming the copy in memory.
	MetadataUpstream MetadataSource = iota
	// MetadataFresh is the copy in memory, within its freshness lifetime;
	// the upstream was not asked.
	MetadataFresh
	// MetadataRevalidating is the copy in memory past its freshness
	// lifetime, served while one background request revalidates it.
	MetadataRevalidating
)

func (s MetadataSource) String() string {
	switch s {
	case MetadataFresh:
		return "fresh"
	case MetadataRevalidating:
		return "revalidating"
	}
	return "upstream"
}

// metadataLifetime is the fresh and stale-while-revalidate windows of a copy
// of res, from the gateway's own (fresh, swr) and the upstream's
// Cache-Control and Age. no-cache, no-store and private mean revalidating
// every request; s-maxage, else max-age, less Age, shortens fresh;
// must-revalidate and proxy-revalidate rule out serving it past fresh. The
// stale window never outlasts fresh.
func metadataLifetime(fresh, swr time.Duration, res registry.MetadataResult) (time.Duration, time.Duration) {
	if res.RevalidateEveryRequest || fresh <= 0 {
		return 0, 0
	}
	var maxAge, sMaxAge time.Duration
	hasMaxAge, hasSMaxAge := false, false
	for _, d := range strings.Split(res.CacheControl, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(d), "=")
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "no-cache", "no-store", "private":
			return 0, 0
		case "must-revalidate", "proxy-revalidate":
			swr = 0
		case "max-age":
			maxAge, hasMaxAge = deltaSeconds(value), true
		case "s-maxage":
			sMaxAge, hasSMaxAge = deltaSeconds(value), true
		}
	}
	if hasSMaxAge {
		maxAge, hasMaxAge = sMaxAge, true
	}
	if hasMaxAge {
		if age := deltaSeconds(res.Age); age > 0 {
			maxAge -= age
		}
		fresh = min(fresh, max(maxAge, 0))
	}
	return fresh, min(swr, fresh)
}

// deltaSeconds parses a Cache-Control or Age delta-seconds value. One that
// does not parse is 0, which RFC 9111 says to treat as already stale.
func deltaSeconds(v string) time.Duration {
	n, err := strconv.ParseInt(strings.Trim(strings.TrimSpace(v), `"`), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return time.Duration(min(n, int64(1<<31))) * time.Second
}

// revalidateMetadata starts one background revalidation of key unless one is
// already running or the Gateway is stopping. It keeps ctx's values (the
// trace, the organization netguard checks) but not its cancellation.
func (g *Gateway) revalidateMetadata(ctx context.Context, key, registryID, ecosystem string, fetch func(ctx context.Context) (metaFetchResult, error)) {
	if g.stopCtx.Err() != nil {
		return
	}
	if _, running := g.metaRevalidating.LoadOrStore(key, struct{}{}); running {
		return
	}
	g.goroutines.Go(withoutInboundSlot(context.WithoutCancel(ctx)), "cache.metadata_revalidate", func(ctx context.Context) {
		defer g.metaRevalidating.Delete(key)
		// A request that came in meanwhile may have refreshed or removed it.
		if cached, ok := g.metaCache.get(key); !ok || time.Since(cached.fetchedAt) < cached.fresh {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, metadataRevalidateTimeout)
		defer cancel()
		defer context.AfterFunc(g.stopCtx, cancel)()
		ctx, span := g.tracer.Start(ctx, "cache.metadata_revalidate", trace.WithAttributes(attribute.String("ecosystem", ecosystem)))
		defer span.End()
		// Shared with a foreground request for the same key, if one starts. A
		// fetch this revalidation starts keeps its bounds.
		bounded := func(fillCtx context.Context) (metaFetchResult, error) {
			fillCtx, cancel := context.WithTimeout(fillCtx, metadataRevalidateTimeout)
			defer cancel()
			defer context.AfterFunc(g.stopCtx, cancel)()
			return fetch(fillCtx)
		}
		if _, err := singleflightDoValue(ctx, g.metaGroup, metaFlightKey(key, g.metaCache.floor(registryID)), bounded); err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
	})
}

// recordMetadataResult counts a live metadata response of tenantID by where
// it came from (or "stale", "error") and notes it on the caller's span.
func (g *Gateway) recordMetadataResult(ctx context.Context, tenantID, ecosystem, result string) {
	g.metadataRequests.Add(ctx, 1, metric.WithAttributes(
		tenantAttr(tenantID),
		attribute.String("ecosystem", ecosystem),
		attribute.String("result", result),
	))
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.SetAttributes(attribute.String("cache.metadata", result))
	}
}
