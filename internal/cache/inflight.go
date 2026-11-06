package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/eventclock"
	"github.com/kurra-dev/kurra/internal/fairqueue"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
)

// Defaults of the in-flight caps, per replica: how many calls each upstream
// host may have open at once in each budget (see UpstreamKind), and how long
// a call queues for a slot before it is refused. The replica-wide artifact
// cap's default comes from the memory limit, see UpstreamInflightTotalFor.
// A call stays open until its response body is read to its end or closed, so
// these bound what the upstream is actually serving, which a rate of request
// starts does not once bodies take seconds.
const (
	defaultUpstreamMaxInflightPerHost = 64
	defaultUpstreamQueueWait          = 5 * time.Second
	// unfairQueuePerSlot bounds each cap's wait line, with fair queuing off,
	// at eight calls per slot, so a burst past that is refused at once rather
	// than held in memory for the queue wait.
	unfairQueuePerSlot = 8
	// hitLaneQueuePerSlot bounds the hit lane's wait line per slot.
	hitLaneQueuePerSlot = 4
)

// spooledFillHeapBytes is the heap measured for one open fill held on the
// spool: its read buffer, its first bytes in memory and the hashes. A
// storage-direct fill holds directBuffers parts instead.
const spooledFillHeapBytes = 512 << 10

// DefaultFillPartBytes is the part a fill sends to storage when the store sets
// none: S3's smallest.
const DefaultFillPartBytes = 5 << 20

// The replica-wide artifact cap's floor and ceiling, and its value without a
// Go memory limit. The ceiling bounds the sockets and spool files open.
const (
	minUpstreamMaxInflightTotal     = 16
	maxUpstreamMaxInflightTotal     = 1024
	defaultUpstreamMaxInflightTotal = 64
)

// minStorageDirectFills is the floor of the derived storage-direct cap.
const minStorageDirectFills = 2

// StorageDirectFillsFor is the default cap on storage-direct fills on a
// replica whose Go memory limit is memLimit bytes, sending parts of partBytes:
// as many as take an eighth of the limit, at least 2, and 16 when no limit is
// set.
func StorageDirectFillsFor(memLimit, partBytes int64) int {
	if memLimit == math.MaxInt64 {
		return defaultStorageDirectFills
	}
	return int(max(minStorageDirectFills, memLimit/8/(directBuffers*max(partBytes, 1))))
}

// UpstreamInflightTotalFor is the default cap on artifact calls open at once
// on a replica whose Go memory limit is memLimit bytes, as
// debug.SetMemoryLimit(-1) reports it, sending parts of partBytes: the
// storage-direct fills StorageDirectFillsFor allows, and as many spooled ones
// as fit in what they leave of half the limit; between 16 and 1024, and 64
// when no limit is set.
func UpstreamInflightTotalFor(memLimit, partBytes int64) int {
	if memLimit == math.MaxInt64 {
		return defaultUpstreamMaxInflightTotal
	}
	direct := int64(StorageDirectFillsFor(memLimit, partBytes))
	spooled := max(0, memLimit/2-direct*directBuffers*partBytes) / spooledFillHeapBytes
	return int(min(max(minUpstreamMaxInflightTotal, spooled+direct), maxUpstreamMaxInflightTotal))
}

// upstreamTotalKey is the slot key of the replica-wide artifact cap with fair
// queuing off.
const upstreamTotalKey = "total"

// UpstreamHostLimit overrides what one upstream host is allowed, by its
// canonical key (registry.HostKey).
type UpstreamHostLimit struct {
	// MaxInflight is the host's cap of calls open at once from this replica,
	// in each budget; 0 keeps the default.
	MaxInflight int
	// ClusterMaxInflight, when set, is the host's cap across the deployment,
	// divided between the live replicas, instead.
	ClusterMaxInflight int
	// RPS and Burst replace the shared rate ceiling of each budget toward the
	// host, from every tenant together; an RPS of 0 keeps the default.
	RPS   float64
	Burst int
}

// upstreamInflight holds the in-flight caps. Artifact fetches and metadata
// reads have separate slots, so long artifact bodies holding every artifact
// slot never make a metadata read wait. total bounds the artifact calls open
// across every host and tenant, the memory a replica spends on fills;
// metadata reads are not counted in it.
//
// With fair queuing on, each budget's slots are handed out by a
// fairqueue.Dispatcher, both sharing one table of each host's pause, breaker
// and adaptive cap, and the metadata checks made while serving a cache hit
// take a fixed lane of each host's metadata cap beside its dispatcher. Off,
// each cap is a first-come line of its own.
type upstreamInflight struct {
	perHost, total int
	queueWait      time.Duration
	limits         map[string]UpstreamHostLimit
	fair           bool
	clock          eventclock.Clock

	hosts              *fairqueue.HostTable
	artifact, metadata *fairqueue.Dispatcher
	lane               *ratelimit.Inflight
	// slots holds the caps with fair queuing off.
	slots    *ratelimit.Inflight
	replicas atomic.Int32
	noTenant sync.Once
}

func newUpstreamInflight() *upstreamInflight {
	c := &upstreamInflight{
		perHost:   defaultUpstreamMaxInflightPerHost,
		total:     UpstreamInflightTotalFor(debug.SetMemoryLimit(-1), DefaultFillPartBytes),
		queueWait: defaultUpstreamQueueWait,
		fair:      true,
		clock:     eventclock.Real{},
	}
	c.replicas.Store(1)
	return c
}

// start builds the slots the options asked for. lockWait, when set, records
// each dispatcher's lock wait.
func (c *upstreamInflight) start(lockWait func(kind string) func(time.Duration)) {
	c.slots = ratelimit.NewInflight()
	if !c.fair {
		return
	}
	limits := make(map[string]fairqueue.HostLimit, len(c.limits))
	for host, l := range c.limits {
		limits[host] = fairqueue.HostLimit{MaxInflight: l.MaxInflight, ClusterMaxInflight: l.ClusterMaxInflight}
	}
	c.hosts = fairqueue.NewHostTable(c.clock)
	cfg := func(kind string, total int, lane bool) fairqueue.Config {
		cfg := fairqueue.Config{PerHost: c.perHost, Total: total, QueueWait: c.queueWait, Limits: limits, Hosts: c.hosts, Lane: lane}
		if lockWait != nil {
			cfg.LockWait = lockWait(kind)
		}
		return cfg
	}
	c.artifact = fairqueue.New(c.clock, cfg("artifact", c.total, false))
	c.metadata = fairqueue.New(c.clock, cfg("metadata", 0, true))
	c.lane = ratelimit.NewInflight()
}

// WithUpstreamInflight sets the in-flight caps: at most perHost calls open
// toward one upstream host in each budget, 0 for no cap. A call waits up to
// queueWait for a slot and is then refused with ErrUpstreamBusy; 0 refuses
// at once.
func WithUpstreamInflight(perHost int, queueWait time.Duration) Option {
	return func(g *Gateway) {
		g.inflightCaps.perHost = perHost
		g.inflightCaps.queueWait = max(queueWait, 0)
	}
}

// WithUpstreamInflightTotal caps the artifact calls open at once on this
// replica, toward every host and from every tenant together, under the same
// queue wait as WithUpstreamInflight; 0 turns the cap off. Without it the cap
// is UpstreamInflightTotalFor the Go memory limit New finds.
func WithUpstreamInflightTotal(n int) Option {
	return func(g *Gateway) { g.inflightCaps.total = n }
}

// WithUpstreamHostLimits overrides the caps and rate ceiling of the hosts
// limits names, by host as an operator writes it; each is keyed by its
// canonical form.
func WithUpstreamHostLimits(limits map[string]UpstreamHostLimit) Option {
	return func(g *Gateway) {
		c := g.inflightCaps
		c.limits = make(map[string]UpstreamHostLimit, len(limits))
		ceilings := make(map[string]upstreamBudget)
		for host, l := range limits {
			key := registry.HostKey(host)
			c.limits[key] = l
			if l.RPS > 0 {
				ceilings[key] = upstreamBudget{l.RPS, float64(max(l.Burst, 1))}
			}
		}
		g.limiter.ceilings = ceilings
	}
}

// WithUpstreamFairQueuing turns fair queuing of upstream slots on (the
// default) or off. Off, each host's cap and the replica's are first-come
// lines, with no tenant isolation, and the queue neither pauses for a
// throttling upstream nor breaks off from a failing one nor adapts its caps;
// the backoff window before the slot stays.
func WithUpstreamFairQueuing(on bool) Option {
	return func(g *Gateway) { g.inflightCaps.fair = on }
}

// UpstreamFairQueuing reports whether upstream slots are handed out by fair
// queuing.
func (g *Gateway) UpstreamFairQueuing() bool { return g.inflightCaps.fair }

// SetUpstreamTenantCount is the count of live tenants in the deployment:
// with two or more, each tenant is kept to half of a host's and of the
// replica's slots and a reserve of each is kept for light tenants; with one,
// it may use them all.
func (g *Gateway) SetUpstreamTenantCount(n int) {
	if c := g.inflightCaps; c.fair {
		c.artifact.SetTenantCount(n)
		c.metadata.SetTenantCount(n)
	}
}

// SetUpstreamReplicas is the count of live replicas a host's cluster-wide cap
// is divided between; 1 without a shared count.
func (g *Gateway) SetUpstreamReplicas(n int) {
	c := g.inflightCaps
	c.replicas.Store(int32(min(max(n, 1), math.MaxInt32))) //nolint:gosec // clamped to the int32 range
	if c.fair {
		c.artifact.SetReplicas(n)
		c.metadata.SetReplicas(n)
	}
}

// hostCap is host's cap with fair queuing off.
func (c *upstreamInflight) hostCap(host string) int {
	if l, ok := c.limits[host]; ok {
		if l.ClusterMaxInflight > 0 {
			r := int(c.replicas.Load())
			return max(1, (l.ClusterMaxInflight+r-1)/r)
		}
		if l.MaxInflight > 0 {
			return l.MaxInflight
		}
	}
	return c.perHost
}

// hitLane is the size of host's lane for metadata checks made while serving
// a cache hit; 0 when there is none, and those take the metadata dispatcher.
func (c *upstreamInflight) hitLane(host string) int {
	if !c.fair {
		return 0
	}
	return fairqueue.LaneOf(c.metadata.ConfiguredCap(host))
}

// capped reports whether a call of kind toward host waits for any slot.
func (c *upstreamInflight) capped(kind UpstreamKind, host string) bool {
	if kind == UpstreamArtifact && c.total > 0 {
		return true
	}
	if c.fair {
		d := c.artifact
		if kind == UpstreamMetadata {
			d = c.metadata
		}
		return d.ConfiguredCap(host) > 0
	}
	return c.hostCap(host) > 0
}

// waiting is the calls waiting for a slot, in every budget and lane.
func (c *upstreamInflight) waiting() int64 {
	n := c.slots.Waiting()
	if c.fair {
		n += c.artifact.Stats().Waiting + c.metadata.Stats().Waiting + c.lane.Waiting()
	}
	return n
}

// mirrorOf is the flow art's calls queue in within their principal's: its
// registry, else its upstream, else its ecosystem.
func mirrorOf(art registry.Artifact) string {
	switch {
	case art.RegistryID != "":
		return art.RegistryID
	case art.UpstreamID != "":
		return art.UpstreamID
	}
	return art.Ecosystem
}

// acquireUpstreamSlot takes a slot of call's kind toward host, its canonical
// key. It returns the release, never nil, or ErrUpstreamBusy, or
// ErrUpstreamBackoff while the upstream throttles call's caller, once the
// call is refused.
func (g *Gateway) acquireUpstreamSlot(ctx context.Context, call UpstreamCall, host string) (func(), error) {
	kind := "artifact"
	if call.Kind == UpstreamMetadata {
		kind = "metadata"
	}
	start := time.Now()
	var release func()
	var err error
	if g.inflightCaps.fair {
		release, err = g.acquireFair(ctx, call, host, kind, start)
	} else {
		release, err = g.acquireUnfair(ctx, call, host)
	}
	g.inflightWait.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		tenantAttr(call.Principal.TenantID), attribute.String("ecosystem", call.Artifact.Ecosystem), attribute.String("kind", kind)))
	return release, err
}

func (g *Gateway) acquireFair(ctx context.Context, call UpstreamCall, host, kind string, start time.Time) (func(), error) {
	c, p, art := g.inflightCaps, call.Principal, call.Artifact
	d := c.artifact
	if call.Kind == UpstreamMetadata {
		d = c.metadata
	} else if p.TenantID == "" {
		c.noTenant.Do(func() {
			slog.WarnContext(ctx, "an upstream artifact call carries no tenant id; fair queuing counts it apart from every tenant", "ecosystem", art.Ecosystem)
		})
	}
	release, err := d.Acquire(ctx, fairqueue.Request{
		Tenant: p.TenantID, Principal: auth.PrincipalKey(ctx, p), Mirror: mirrorOf(art), Host: host,
		Caller: upstreamCaller(art, call.Adapter), Unpaused: !call.Throttled, Waiters: call.Waiters,
	})
	g.fqWait.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		tenantAttr(p.TenantID), attribute.String("dispatcher", kind), attribute.Bool("ran", err == nil), attribute.String("host", hostLabel(host))))
	if err == nil {
		return release, nil
	}
	var busy *fairqueue.Busy
	if errors.As(err, &busy) {
		return noRelease, g.refusalOf(ctx, p.TenantID, art, busy)
	}
	return noRelease, fmt.Errorf("cache: upstream in-flight wait: %w", err)
}

// hostLabel is host as a metric may name it: a public upstream of the alias
// table, else "other", since every other host is a tenant's to name.
func hostLabel(host string) string {
	if registry.IsAliasedHost(host) {
		return host
	}
	return "other"
}

// refusalOf is the error a dispatcher's refusal b of tenantID's call for art
// answers with, counted by reason: the upstream's own throttling while it
// pauses the caller, as checkBackoff answers before the slot, and
// ErrUpstreamBusy for every other.
func (g *Gateway) refusalOf(ctx context.Context, tenantID string, art registry.Artifact, b *fairqueue.Busy) error {
	reason := string(b.Reason)
	switch b.Reason {
	case fairqueue.ReasonQueueWait:
		reason = "upstream_queue_wait"
	case fairqueue.ReasonQueueFull:
		reason = "upstream_queue_full"
	}
	g.countRefusal(ctx, tenantID, art.Ecosystem, reason)
	if b.Reason == fairqueue.ReasonUpstreamBackoff {
		g.recordBackoff(tenantID, art, b.Status, "rejected")
		return &ErrUpstreamBackoff{Artifact: art, StatusCode: b.Status, RetryAfter: b.RetryAfter}
	}
	return &ErrUpstreamBusy{Artifact: art, RetryAfter: b.RetryAfter, Reason: reason}
}

// acquireUnfair takes a slot under the host's cap, then, for an artifact,
// under the replica's, so a call queueing behind the host's holds none of the
// replica's slots.
func (g *Gateway) acquireUnfair(ctx context.Context, call UpstreamCall, host string) (func(), error) {
	c, art := g.inflightCaps, call.Artifact
	prefix, total := "", c.total
	if call.Kind == UpstreamMetadata {
		prefix, total = "meta:", 0
	}
	perHost := c.hostCap(host)
	if perHost <= 0 && total <= 0 {
		return noRelease, nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, c.queueWait)
	defer cancel()
	// Acquire's release is a no-op after a refusal, so release gives back
	// whatever was taken. key is the cap waited on last, the one that refused.
	key := prefix + "host:" + host
	releaseHost, err := c.slots.AcquireQueued(waitCtx, key, perHost, perHost*unfairQueuePerSlot, c.queueWait)
	releaseTotal := noRelease
	if err == nil {
		key = upstreamTotalKey
		releaseTotal, err = c.slots.AcquireQueued(waitCtx, key, total, total*unfairQueuePerSlot, c.queueWait)
	}
	release := func() { releaseTotal(); releaseHost() }
	if err == nil {
		return release, nil
	}
	release()
	var full *ratelimit.QueueFullError
	switch {
	case errors.As(err, &full):
		g.countRefusal(ctx, call.Principal.TenantID, art.Ecosystem, "upstream_queue_full")
		return noRelease, &ErrUpstreamBusy{Artifact: art, RetryAfter: retryAfterFor(max(full.Wait, c.queueWait), c.queueWait), Reason: "upstream_queue_full"}
	case ctx.Err() != nil:
		return noRelease, fmt.Errorf("cache: upstream in-flight wait: %w", ctx.Err())
	}
	g.countRefusal(ctx, call.Principal.TenantID, art.Ecosystem, "upstream_queue_wait")
	return noRelease, &ErrUpstreamBusy{Artifact: art, RetryAfter: retryAfterFor(max(c.slots.Drain(key), c.queueWait), c.queueWait), Reason: "upstream_queue_wait"}
}

// hitLaneKey marks a context as serving a cache hit.
type hitLaneKey struct{}

// withHitLane marks ctx as serving a cache hit: the metadata checks made
// under it take the hit lane.
func withHitLane(ctx context.Context) context.Context {
	return context.WithValue(ctx, hitLaneKey{}, true)
}

// WithHitLane marks ctx as serving a copy kurra already holds, for a serving
// path that revalidates that copy through CallUpstream itself: its metadata
// call takes the host's hit lane, and is refused at once rather than queued
// when the lane is full.
func WithHitLane(ctx context.Context) context.Context { return withHitLane(ctx) }

// withoutHitLane is ctx no longer serving a cache hit, for a fill started
// under one.
func withoutHitLane(ctx context.Context) context.Context {
	if onHitLane(ctx) {
		return context.WithValue(ctx, hitLaneKey{}, false)
	}
	return ctx
}

func onHitLane(ctx context.Context) bool {
	on, _ := ctx.Value(hitLaneKey{}).(bool)
	return on
}

// errHitLane refuses a metadata check made while serving a cache hit that
// would have had to wait behind other calls: the check's gate answers with
// its own posture for a check that cannot be made, at once.
type errHitLane struct {
	art    registry.Artifact
	reason string
}

func (e *errHitLane) Error() string {
	return fmt.Sprintf("cache: upstream check for cached %s not made (%s)", e.art.CacheKey(), e.reason)
}

// Reasons a hit lane refuses a check.
const (
	hitLaneTokens = "hit_lane_tokens"
	hitLaneFull   = "hit_lane_full"
)

// beforeHitLane is beforeUpstream for a metadata check made while serving a
// cache hit, in host's lane of size lane: it waits only behind other hits'
// checks, takes its tokens only if they are there now, and is refused while
// the upstream pauses its caller or the host's breaker is not closed.
func (g *Gateway) beforeHitLane(ctx context.Context, call UpstreamCall, host string, lane int) (context.Context, *registry.Credential, func(), error) {
	c, p, art := g.inflightCaps, call.Principal, call.Artifact
	if err := c.hosts.Refusal(host, upstreamCaller(art, call.Adapter), call.Throttled); err != nil {
		var busy *fairqueue.Busy
		if errors.As(err, &busy) {
			return ctx, nil, noRelease, g.refusalOf(ctx, p.TenantID, art, busy)
		}
		return ctx, nil, noRelease, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, c.queueWait)
	release, err := c.lane.AcquireQueued(waitCtx, "lane:"+host, lane, lane*hitLaneQueuePerSlot, 0)
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return ctx, nil, noRelease, fmt.Errorf("cache: upstream in-flight wait: %w", ctx.Err())
		}
		g.countRefusal(ctx, p.TenantID, art.Ecosystem, hitLaneFull)
		return ctx, nil, noRelease, &errHitLane{art: art, reason: hitLaneFull}
	}
	var cred *registry.Credential
	own := credentialBudget{}
	if !call.Anonymous {
		resolved, got, err := g.lookupCredential(ctx, p, art)
		if err != nil {
			release()
			return ctx, nil, noRelease, err
		}
		cred, own = got, credentialBudgetOf(resolved)
	}
	if !g.limiter.Allow(call.Kind, p.TenantID, g.upstreamRateKey(art, call.Adapter), host, own) {
		release()
		g.countRefusal(ctx, p.TenantID, art.Ecosystem, hitLaneTokens)
		return ctx, nil, noRelease, &errHitLane{art: art, reason: hitLaneTokens}
	}
	if cred != nil {
		g.markCredentialUsed(p, art)
	}
	return ctx, cred, release, nil
}

// slotBody holds an upstream slot while its body is open, giving it back once
// when the body is read to its end, a read fails, or it is closed. A caller
// that reads to EOF and never closes still frees the slot.
type slotBody struct {
	io.ReadCloser
	release func()
}

func (b *slotBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.release()
	}
	return n, err
}

func (b *slotBody) Close() error {
	err := b.ReadCloser.Close()
	b.release()
	return err
}

// BodySize implements registry.SizedBody.
func (b *slotBody) BodySize() int64 { return registry.BodySize(b.ReadCloser) }
