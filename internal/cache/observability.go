package cache

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/kurra-dev/kurra/internal/fairqueue"
)

// lockWaitBuckets resolve the dispatcher lock's waits, which are microseconds
// when it is healthy; the default buckets start at 5 s.
var lockWaitBuckets = []float64{1e-6, 2.5e-6, 5e-6, 1e-5, 2.5e-5, 5e-5, 1e-4, 2.5e-4, 5e-4, 1e-3, 2.5e-3, 5e-3, 0.01, 0.025, 0.1, 1}

// WithObservability wires tp/mp into Gateway for the fetch path's tracing
// and metrics — see deliver/fetchUpstream/populate/FetchMetadataLive. Without this option, Gateway stays on the genuine
// no-op providers New sets by default, so every instrumented call site is
// unconditional and free when tracing/metrics are disabled — see
// the architecture doc.
func WithObservability(tp trace.TracerProvider, mp metric.MeterProvider) Option {
	return func(g *Gateway) {
		g.tracer = tp.Tracer("kurra/cache")
		meter := mp.Meter("kurra/cache")
		if c, err := meter.Int64Counter("cache.requests",
			metric.WithDescription("Cache fetch requests, by tenant, hit/miss and ecosystem"),
		); err == nil {
			g.cacheRequests = c
		}
		if c, err := meter.Int64Counter("cache.metadata_requests",
			metric.WithDescription("Live metadata responses, by tenant, ecosystem and result: fresh (from memory), revalidating (from memory while a background request revalidates), upstream, stale (upstream failing) or error"),
		); err == nil {
			g.metadataRequests = c
		}
		if h, err := meter.Float64Histogram("cache.upstream_fetch.duration",
			metric.WithDescription("Duration of an upstream registry fetch, by tenant and ecosystem"),
			metric.WithUnit("s"),
		); err == nil {
			g.upstreamFetchDuration = h
		}
		if h, err := meter.Float64Histogram("cache.upstream_rate_limit.wait",
			metric.WithDescription("Time spent waiting on the upstream rate limiter, by tenant and ecosystem"),
			metric.WithUnit("s"),
		); err == nil {
			g.rateLimitWait = h
		}
		if h, err := meter.Float64Histogram("cache.upstream_inflight.wait",
			metric.WithDescription("Time spent queueing for an upstream in-flight slot, by tenant, ecosystem and kind (artifact or metadata)"),
			metric.WithUnit("s"),
		); err == nil {
			g.inflightWait = h
		}
		if h, err := meter.Float64Histogram("cache.promote.duration",
			metric.WithDescription("Time to publish a checked object from its staging name to its key, for a store that cannot commit, by tenant and ecosystem"),
			metric.WithUnit("s"),
		); err == nil {
			g.promoteDuration = h
		}
		if h, err := meter.Float64Histogram("cache.commit.duration",
			metric.WithDescription("Time to commit a cold file to its key once its checks passed, by tenant, ecosystem and kind (put or multipart)"),
			metric.WithUnit("s"),
		); err == nil {
			g.commitDuration = h
		}
		if c, err := meter.Int64UpDownCounter("cache.fill.active",
			metric.WithDescription("Cold fills running, by tenant and state: queued (waiting for an upstream slot, the rate limit and the upstream's answer), waiting_peer, filling, waiting_check (fetched, waiting for a turn to be checked), checking or committing. Their sum is the fills open on the replica, the measure to scale replicas on"),
		); err == nil {
			g.fillActive = c
		}
		if h, err := meter.Float64Histogram("cache.fill.duration",
			metric.WithDescription("Duration of a cold fill, by tenant and outcome: stored, stored_by_peer, refused or failed"),
			metric.WithUnit("s"),
		); err == nil {
			g.fillDuration = h
		}
		if h, err := meter.Float64Histogram("cache.fill.wait",
			metric.WithDescription("How long a request waited on a cold fill, by tenant and outcome: stored, stored_by_peer, refused, failed, or left when its client went first"),
			metric.WithUnit("s"),
		); err == nil {
			g.fillWait = h
		}
		if h, err := meter.Int64Histogram("cache.fill.subscribers",
			metric.WithDescription("Requests that waited on one cold fill, the one that started it included, by tenant"),
		); err == nil {
			g.fillSubscribers = h
		}
		if c, err := meter.Int64Counter("cache.spool.refused",
			metric.WithDescription("Cold fills the local spool could not hold, by tenant, ecosystem and kind: refused (answered 503) or storage_direct (sent to storage from memory)"),
		); err == nil {
			g.spoolRefused = c
		}
		if c, err := meter.Int64Counter("cache.refused",
			metric.WithDescription("Requests refused for want of room on this replica, by tenant, ecosystem and reason: upstream_queue_full, upstream_queue_wait, tenant_queue_full, host_queue_full, wait_estimate, evicted, upstream_backoff (the upstream throttles the caller), upstream_unavailable (the host's breaker is open), upstream_rate_limit, hit_lane_full, hit_lane_tokens, spool_full, spool_never_fits, remembered (the refusal of a file that can never be held, made a moment ago), or quota_share (the tenant has used its fair share of an anonymous upstream pull limit others are owed)"),
		); err == nil {
			g.refusals = c
		}
		g.observed = true
		if h, err := meter.Float64Histogram("cache.upstream_fq.wait",
			metric.WithDescription("Time an upstream call waited for a fair-queued slot, by tenant, dispatcher (artifact or metadata), whether it ran, and host (a public upstream, else other)"),
			metric.WithUnit("s"),
		); err == nil {
			g.fqWait = h
		}
		if h, err := meter.Float64Histogram("cache.upstream_fq.lock_wait",
			metric.WithDescription("Time spent waiting for a fair-queuing dispatcher's lock, by dispatcher"),
			metric.WithUnit("s"),
			metric.WithExplicitBucketBoundaries(lockWaitBuckets...),
		); err == nil {
			g.fqLockWait = h
		}
		if c, err := meter.Int64Counter("cache.upstream_fq.slot_held_waiting",
			metric.WithDescription("Upstream calls that began waiting for a credential's rate-limit token while already holding an upstream slot, by tenant"),
		); err == nil {
			g.slotHeldWaiting = c
		}
		registerFairQueueMetrics(g, meter)
		if c, err := meter.Int64Counter("cache.fill.discarded",
			metric.WithDescription("Bytes fetched from an upstream by cold fills that stored nothing, by tenant and ecosystem"),
			metric.WithUnit("By"),
		); err == nil {
			g.fillDiscarded = c
		}
		if h, err := meter.Float64Histogram("cache.spool.write.duration",
			metric.WithDescription("Time for one write of a cold file's bytes to the spool's disk, by tenant"),
			metric.WithUnit("s"),
		); err == nil {
			g.spoolWriteDuration = h
		}
		_, _ = meter.Int64ObservableGauge("cache.upstream_inflight.queued",
			metric.WithDescription("Upstream calls waiting for an in-flight slot"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				if c := g.inflightCaps; c.slots != nil {
					o.Observe(c.waiting())
				}
				return nil
			}),
		)
		_, _ = meter.Int64ObservableGauge("cache.fill.slots",
			metric.WithDescription("Cold fills holding a replica-wide slot, by kind: storage_direct (sent to storage from memory) or check (checking and committing)"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				o.Observe(int64(g.directSlots.inUse()), metric.WithAttributes(attribute.String("kind", "storage_direct")))
				o.Observe(int64(g.checkSlots.inUse()), metric.WithAttributes(attribute.String("kind", "check")))
				return nil
			}),
		)
		_, _ = meter.Int64ObservableGauge("cache.spool.bytes",
			metric.WithDescription("Bytes the spool budget holds for cold files, in memory and on local disk, by state: filling (being fetched and checked) or serving (committed and being read)"),
			metric.WithUnit("By"),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				o.Observe(g.spoolBudget.inUse(), metric.WithAttributes(attribute.String("state", "filling")))
				o.Observe(g.spoolServing.Load(), metric.WithAttributes(attribute.String("state", "serving")))
				return nil
			}),
		)
		if c, err := meter.Int64Counter("cache.upstream_backoff",
			metric.WithDescription("Upstream 429/503 backoff windows opened and fetches rejected by one, by tenant, ecosystem, status and event"),
		); err == nil {
			g.backoffEvents = c
		}
		if c, err := meter.Int64Counter("cache.digest_changes",
			metric.WithDescription("Files an upstream served with different bytes than it served before, by tenant and ecosystem"),
		); err == nil {
			g.digestChanges = c
		}
		if c, err := meter.Int64Counter("cache.reputation_unchecked",
			metric.WithDescription("Names the reputation check let through because it had no popular names to compare them with, by tenant and ecosystem"),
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
	g.fqWait, _ = meter.Float64Histogram("cache.upstream_fq.wait")
	g.fqLockWait, _ = meter.Float64Histogram("cache.upstream_fq.lock_wait")
	g.slotHeldWaiting, _ = meter.Int64Counter("cache.upstream_fq.slot_held_waiting")
	g.promoteDuration, _ = meter.Float64Histogram("cache.promote.duration")
	g.commitDuration, _ = meter.Float64Histogram("cache.commit.duration")
	g.fillActive, _ = meter.Int64UpDownCounter("cache.fill.active")
	g.fillDuration, _ = meter.Float64Histogram("cache.fill.duration")
	g.fillWait, _ = meter.Float64Histogram("cache.fill.wait")
	g.fillSubscribers, _ = meter.Int64Histogram("cache.fill.subscribers")
	g.spoolRefused, _ = meter.Int64Counter("cache.spool.refused")
	g.refusals, _ = meter.Int64Counter("cache.refused")
	g.fillDiscarded, _ = meter.Int64Counter("cache.fill.discarded")
	g.spoolWriteDuration, _ = meter.Float64Histogram("cache.spool.write.duration")
	g.backoffEvents, _ = meter.Int64Counter("cache.upstream_backoff")
	g.digestChanges, _ = meter.Int64Counter("cache.digest_changes")
	g.reputationUnchecked, _ = meter.Int64Counter("cache.reputation_unchecked")
}

// tenantAttr is the tenant_id attribute of every tenant-scoped metric.
func tenantAttr(tenantID string) attribute.KeyValue {
	return attribute.String("tenant_id", tenantID)
}

// registerFairQueueMetrics registers the fair-queuing dispatchers' gauges and
// counters, each read from atomics at scrape, never under a dispatcher's
// lock. What a tenant queues, holds or is held to is by tenant; what a
// dispatch does is by dispatcher alone. None has a host label.
func registerFairQueueMetrics(g *Gateway, meter metric.Meter) {
	dispatchers := func() []struct {
		kind string
		d    *fairqueue.Dispatcher
	} {
		c := g.inflightCaps
		if c.artifact == nil {
			return nil
		}
		return []struct {
			kind string
			d    *fairqueue.Dispatcher
		}{{"artifact", c.artifact}, {"metadata", c.metadata}}
	}
	gauge := func(name, desc string, read func(fairqueue.Stats) int64) {
		_, _ = meter.Int64ObservableGauge(name, metric.WithDescription(desc),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				for _, x := range dispatchers() {
					o.Observe(read(x.d.Stats()), metric.WithAttributes(attribute.String("dispatcher", x.kind)))
				}
				return nil
			}))
	}
	counter := func(name, desc string, read func(fairqueue.Stats) int64) {
		_, _ = meter.Int64ObservableCounter(name, metric.WithDescription(desc),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				for _, x := range dispatchers() {
					o.Observe(read(x.d.Stats()), metric.WithAttributes(attribute.String("dispatcher", x.kind)))
				}
				return nil
			}))
	}
	// A tenant's gauge is left out while it is 0, so an idle tenant's series
	// ends; its counters are always reported.
	eachTenant := func(o metric.Int64Observer, skipZero bool, read func(fairqueue.TenantStats) int64) {
		for _, x := range dispatchers() {
			x.d.EachTenant(func(tenant string, s fairqueue.TenantStats) {
				if v := read(s); v != 0 || !skipZero {
					o.Observe(v, metric.WithAttributes(attribute.String("dispatcher", x.kind), tenantAttr(tenant)))
				}
			})
		}
	}
	tenantGauge := func(name, desc string, read func(fairqueue.TenantStats) int64) {
		_, _ = meter.Int64ObservableGauge(name, metric.WithDescription(desc),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				eachTenant(o, true, read)
				return nil
			}))
	}
	tenantCounter := func(name, desc string, read func(fairqueue.TenantStats) int64) {
		_, _ = meter.Int64ObservableCounter(name, metric.WithDescription(desc),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				eachTenant(o, false, read)
				return nil
			}))
	}
	tenantGauge("cache.upstream_fq.waiting", "Upstream calls queued for a fair-queued slot, by dispatcher (artifact or metadata) and tenant",
		func(s fairqueue.TenantStats) int64 { return s.Waiting })
	tenantGauge("cache.upstream_fq.executing", "Upstream calls holding a fair-queued slot, by dispatcher and tenant",
		func(s fairqueue.TenantStats) int64 { return s.Executing })
	gauge("cache.upstream_fq.active_tenants", "Tenants with an upstream call queued or holding a slot, by dispatcher",
		func(s fairqueue.Stats) int64 { return s.ActiveTenants })
	counter("cache.upstream_fq.host_skips", "Hosts with calls queued that a dispatch passed over because the host was cut off or full, by dispatcher",
		func(s fairqueue.Stats) int64 { return s.HostSkips })
	counter("cache.upstream_fq.total_binding", "Slots handed out while the replica's artifact cap bound, by dispatcher",
		func(s fairqueue.Stats) int64 { return s.TotalBinding })
	tenantCounter("cache.upstream_fq.reserve_starts", "Slots handed out of the reserve kept for light tenants, by dispatcher and the tenant served",
		func(s fairqueue.TenantStats) int64 { return s.ReserveStarts })
	counter("cache.upstream_fq.reserve_full", "Dispatches in which the reserve kept for light tenants held a busier tenant back, by dispatcher",
		func(s fairqueue.Stats) int64 { return s.ReserveFull })
	tenantCounter("cache.upstream_fq.ceiling_holds", "Times a tenant with calls queued reached its half of a host or of the replica, by dispatcher and tenant",
		func(s fairqueue.TenantStats) int64 { return s.CeilingHolds })
	tenantCounter("cache.upstream_fq.orphan_deferrals", "Queued fills nobody waits on any more that stood aside for another tenant's call, by dispatcher and the fill's tenant",
		func(s fairqueue.TenantStats) int64 { return s.OrphanDeferrals })
	_, _ = meter.Int64ObservableGauge("cache.upstream_fq.host_state",
		metric.WithDescription("Upstream hosts by state: paused (throttling a caller), open (cut off by the breaker) or half_open (letting one probe through)"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if c := g.inflightCaps; c.hosts != nil {
				s := c.hosts.Stats()
				o.Observe(s.Paused, metric.WithAttributes(attribute.String("state", "paused")))
				o.Observe(s.Open, metric.WithAttributes(attribute.String("state", "open")))
				o.Observe(s.HalfOpen, metric.WithAttributes(attribute.String("state", "half_open")))
			}
			return nil
		}))
	_, _ = meter.Int64ObservableCounter("cache.upstream_fq.aimd_reductions",
		metric.WithDescription("Times a host's adaptive cap was halved on a 503 or a response-header timeout"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			if c := g.inflightCaps; c.hosts != nil {
				o.Observe(c.hosts.Stats().AIMDReductions)
			}
			return nil
		}))
}

// countRefusal counts a request of tenantID refused for want of room, for
// reason (see cache.refused).
func (g *Gateway) countRefusal(ctx context.Context, tenantID, ecosystem, reason string) {
	g.refusals.Add(ctx, 1, metric.WithAttributes(tenantAttr(tenantID), attribute.String("ecosystem", ecosystem), attribute.String("reason", reason)))
}

// recordCacheResult increments Gateway.cacheRequests (labels: tenant,
// ecosystem, result) and annotates the current span, if one is recording,
// with the hit/miss outcome. No new span: deliver's hit/miss decision is a
// moment within the caller's existing (HTTP request, or whatever ctx carries)
// span, not its own unit of work.
func recordCacheResult(ctx context.Context, g *Gateway, tenantID, ecosystem string, hit bool) {
	result := "miss"
	if hit {
		result = "hit"
	}
	g.cacheRequests.Add(ctx, 1, metric.WithAttributes(
		tenantAttr(tenantID),
		attribute.String("ecosystem", ecosystem),
		attribute.String("result", result),
	))
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.SetAttributes(attribute.Bool("cache.hit", hit), attribute.String("ecosystem", ecosystem))
	}
}
