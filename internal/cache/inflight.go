package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/registry"
)

// Defaults of the in-flight caps, per replica: how many calls each upstream
// host, and each tenant toward it, may have open at once in each budget (see
// UpstreamKind), and how long a call queues for a slot before it is refused.
// The replica-wide artifact cap's default comes from the memory limit, see
// UpstreamInflightTotalFor.
// A call stays open until its response body is read to its end or closed, so
// these bound what the upstream is actually serving, which a rate of request
// starts does not once bodies take seconds.
const (
	defaultUpstreamMaxInflightPerHost   = 64
	defaultUpstreamMaxInflightPerTenant = 32
	defaultUpstreamQueueWait            = 5 * time.Second
	// defaultUpstreamQueuePerSlot bounds the calls waiting for a cap's slots
	// at eight times the cap, so a burst past that is refused at once rather
	// than held in memory for the queue wait. Within it, a call is refused at
	// once only when the line ahead is expected to take longer than the
	// queue wait to drain.
	defaultUpstreamQueuePerSlot = 8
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

// upstreamTotalKey is the slot key of the replica-wide artifact cap.
const upstreamTotalKey = "total"

// upstreamTenantKey is the slot key of a tenant's share of the replica-wide
// artifact cap, across every host.
func upstreamTenantKey(tenant string) string { return "share:" + tenant }

// tenantShareOf is a tenant's share of a replica-wide artifact cap of total:
// half of it, never under the per-host tenant cap, and none (0) without a
// replica-wide cap.
func tenantShareOf(total, perTenant int) int {
	if total <= 0 {
		return 0
	}
	return min(total, max(total/2, perTenant))
}

// upstreamInflight holds the in-flight caps. Artifact fetches and metadata
// reads have separate slots, so long artifact bodies holding every artifact
// slot never make a metadata read wait. total bounds the artifact calls open
// across every host and tenant, the memory a replica spends on fills;
// metadata reads are not counted in it.
type upstreamInflight struct {
	slots                     *ratelimit.Inflight
	perHost, perTenant, total int
	queueWait                 time.Duration
	// queuePerSlot bounds each cap's wait line at that many calls per slot;
	// 0 does not bound it.
	queuePerSlot int
}

func newUpstreamInflight() upstreamInflight {
	return upstreamInflight{
		slots:        ratelimit.NewInflight(),
		perHost:      defaultUpstreamMaxInflightPerHost,
		perTenant:    defaultUpstreamMaxInflightPerTenant,
		total:        UpstreamInflightTotalFor(debug.SetMemoryLimit(-1), DefaultFillPartBytes),
		queueWait:    defaultUpstreamQueueWait,
		queuePerSlot: defaultUpstreamQueuePerSlot,
	}
}

// WithUpstreamQueue bounds the calls waiting for each in-flight cap's slots
// at perSlot per slot; a call past that, or one the line ahead of which is
// expected to take longer than the queue wait, is refused at once with
// ErrUpstreamBusy. 0 does not bound them; negative keeps the default, 8.
func WithUpstreamQueue(perSlot int) Option {
	return func(g *Gateway) {
		if perSlot >= 0 {
			g.inflightCaps.queuePerSlot = perSlot
		}
	}
}

// acquire takes a slot of key under limit, its wait line bounded by
// queuePerSlot and by the queue wait.
func (c upstreamInflight) acquire(ctx context.Context, key string, limit int) (func(), error) {
	return c.slots.AcquireQueued(ctx, key, limit, limit*c.queuePerSlot, c.queueWait)
}

// WithUpstreamInflight sets the in-flight caps: at most perHost calls open
// toward one upstream host, and perTenant from one tenant toward it, in each
// budget. A call waits up to queueWait for a slot and is then refused with
// ErrUpstreamBusy; 0 refuses at once. A cap of 0 turns that cap off.
func WithUpstreamInflight(perHost, perTenant int, queueWait time.Duration) Option {
	return func(g *Gateway) {
		g.inflightCaps.perHost = perHost
		g.inflightCaps.perTenant = perTenant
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

// acquireUpstreamSlot takes a slot of kind under the tenant's cap toward the
// upstream, then under the host's, then, for an artifact, under the
// replica's, so a call queueing behind a narrower cap holds none of a wider
// one's slots. It returns the release, never nil, or ErrUpstreamBusy once the
// queue wait runs out.
func (g *Gateway) acquireUpstreamSlot(ctx context.Context, kind UpstreamKind, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (func(), error) {
	c := g.inflightCaps
	prefix, kindLabel, total := "", "artifact", c.total
	if kind == UpstreamMetadata {
		prefix, kindLabel, total = "meta:", "metadata", 0
	}
	if c.perHost <= 0 && c.perTenant <= 0 && total <= 0 {
		return noRelease, nil
	}
	host := upstreamHostKey(art, adapter)

	start := time.Now()
	waitCtx, cancel := context.WithTimeout(ctx, c.queueWait)
	defer cancel()
	// Acquire's release is a no-op after a refusal, so release gives back
	// whatever was taken. key is the cap waited on last, the one that refused.
	// A tenant's artifact calls toward every host together take at most half
	// the replica's cap, so one tenant fetching from many hosts leaves room.
	key := upstreamTenantKey(principal.TenantID)
	releaseShare, err := c.acquire(waitCtx, key, tenantShareOf(total, c.perTenant))
	releaseTenant, releaseHost, releaseTotal := noRelease, noRelease, noRelease
	if err == nil {
		key = prefix + "tenant:" + principal.TenantID + ":" + host
		releaseTenant, err = c.acquire(waitCtx, key, c.perTenant)
	}
	if err == nil {
		key = prefix + "host:" + host
		releaseHost, err = c.acquire(waitCtx, key, c.perHost)
	}
	if err == nil {
		key = upstreamTotalKey
		releaseTotal, err = c.acquire(waitCtx, key, total)
	}
	release := func() { releaseTotal(); releaseHost(); releaseTenant(); releaseShare() }
	g.inflightWait.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("ecosystem", art.Ecosystem), attribute.String("kind", kindLabel)))
	if err == nil {
		return release, nil
	}
	release()
	var full *ratelimit.QueueFullError
	switch {
	case errors.As(err, &full):
		g.countRefusal(ctx, art.Ecosystem, "upstream_queue_full")
		return noRelease, &ErrUpstreamBusy{Artifact: art, RetryAfter: retryAfterFor(max(full.Wait, c.queueWait), c.queueWait)}
	case ctx.Err() != nil:
		return noRelease, fmt.Errorf("cache: upstream in-flight wait: %w", ctx.Err())
	}
	g.countRefusal(ctx, art.Ecosystem, "upstream_queue_wait")
	return noRelease, &ErrUpstreamBusy{Artifact: art, RetryAfter: retryAfterFor(max(c.slots.Drain(key), c.queueWait), c.queueWait)}
}

// upstreamHostKey is the upstream host art is fetched from, falling back to
// its ecosystem for an adapter with one fixed upstream. Unlike
// upstreamRateKey it does not split by credential: the cap protects the host.
func upstreamHostKey(art registry.Artifact, adapter registry.Adapter) string {
	if h, ok := adapter.(upstreamHoster); ok {
		return h.UpstreamHost()
	}
	return art.Ecosystem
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
