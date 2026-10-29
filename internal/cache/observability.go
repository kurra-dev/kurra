package cache

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// WithObservability wires tp/mp into Gateway for the fetch path's tracing
// and metrics — see fetchMode/fetchUpstream/populate/fetchDirect/
// FetchMetadataLive. Without this option, Gateway stays on the genuine
// no-op providers New sets by default, so every instrumented call site is
// unconditional and free when tracing/metrics are disabled — see
// the architecture doc.
func WithObservability(tp trace.TracerProvider, mp metric.MeterProvider) Option {
	return func(g *Gateway) {
		g.tracer = tp.Tracer("kurra/cache")
		meter := mp.Meter("kurra/cache")
		if c, err := meter.Int64Counter("cache.requests",
			metric.WithDescription("Cache fetch requests, by hit/miss and ecosystem"),
		); err == nil {
			g.cacheRequests = c
		}
		if c, err := meter.Int64Counter("cache.metadata_requests",
			metric.WithDescription("Live metadata responses, by ecosystem and result: fresh (from memory), revalidating (from memory while a background request revalidates), upstream, stale (upstream failing) or error"),
		); err == nil {
			g.metadataRequests = c
		}
		if h, err := meter.Float64Histogram("cache.upstream_fetch.duration",
			metric.WithDescription("Duration of an upstream registry fetch"),
			metric.WithUnit("s"),
		); err == nil {
			g.upstreamFetchDuration = h
		}
		if h, err := meter.Float64Histogram("cache.upstream_rate_limit.wait",
			metric.WithDescription("Time spent waiting on the upstream rate limiter"),
			metric.WithUnit("s"),
		); err == nil {
			g.rateLimitWait = h
		}
		if h, err := meter.Float64Histogram("cache.upstream_inflight.wait",
			metric.WithDescription("Time spent queueing for an upstream in-flight slot, by ecosystem and kind (artifact or metadata)"),
			metric.WithUnit("s"),
		); err == nil {
			g.inflightWait = h
		}
		if h, err := meter.Float64Histogram("cache.promote.duration",
			metric.WithDescription("Time to publish a checked object from its staging name to its key"),
			metric.WithUnit("s"),
		); err == nil {
			g.promoteDuration = h
		}
		if c, err := meter.Int64Counter("cache.upstream_backoff",
			metric.WithDescription("Upstream 429/503 backoff windows opened and fetches rejected by one, by ecosystem, status and event"),
		); err == nil {
			g.backoffEvents = c
		}
		if c, err := meter.Int64Counter("cache.digest_changes",
			metric.WithDescription("Files an upstream served with different bytes than it served before, by ecosystem"),
		); err == nil {
			g.digestChanges = c
		}
		if c, err := meter.Int64Counter("cache.reputation_unchecked",
			metric.WithDescription("Names the reputation check let through because it had no popular names to compare them with, by ecosystem"),
		); err == nil {
			g.reputationUnchecked = c
		}
	}
}

// defaultObservability sets Gateway's tracer/meter-backed fields to real
// no-op instruments (not nil) — every instrumented call site elsewhere in
// this package can then call them unconditionally rather than nil-checking
// on every fetch.
func defaultObservability(g *Gateway) {
	g.tracer = tracenoop.NewTracerProvider().Tracer("kurra/cache")
	meter := metricnoop.NewMeterProvider().Meter("kurra/cache")
	g.cacheRequests, _ = meter.Int64Counter("cache.requests")
	g.metadataRequests, _ = meter.Int64Counter("cache.metadata_requests")
	g.upstreamFetchDuration, _ = meter.Float64Histogram("cache.upstream_fetch.duration")
	g.rateLimitWait, _ = meter.Float64Histogram("cache.upstream_rate_limit.wait")
	g.inflightWait, _ = meter.Float64Histogram("cache.upstream_inflight.wait")
	g.promoteDuration, _ = meter.Float64Histogram("cache.promote.duration")
	g.backoffEvents, _ = meter.Int64Counter("cache.upstream_backoff")
	g.digestChanges, _ = meter.Int64Counter("cache.digest_changes")
	g.reputationUnchecked, _ = meter.Int64Counter("cache.reputation_unchecked")
}

// recordCacheResult increments Gateway.cacheRequests (label: ecosystem,
// result — both bounded, fixed sets; deliberately never a tenant ID, which
// would be unbounded Prometheus cardinality — see the architecture doc) and
// annotates the current span, if one is recording, with the hit/miss
// outcome. No new span: fetchMode's hit/miss decision is a moment within
// the caller's existing (HTTP request, or whatever ctx carries) span, not
// its own unit of work.
func recordCacheResult(ctx context.Context, g *Gateway, ecosystem string, hit bool) {
	result := "miss"
	if hit {
		result = "hit"
	}
	g.cacheRequests.Add(ctx, 1, metric.WithAttributes(
		attribute.String("ecosystem", ecosystem),
		attribute.String("result", result),
	))
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.SetAttributes(attribute.Bool("cache.hit", hit), attribute.String("ecosystem", ecosystem))
	}
}
