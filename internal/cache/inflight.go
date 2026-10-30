package cache

import (
	"context"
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
	defaultUpstreamMaxInflightPerTenant = 16
	defaultUpstreamQueueWait            = 5 * time.Second
)

// fillHeapBytes is the heap measured for one open fill of a file big enough
// for a multipart upload: the S3 uploader's part buffers.
const fillHeapBytes = 10 << 20

// The replica-wide artifact cap's floor, and its value without a Go memory
// limit.
const (
	minUpstreamMaxInflightTotal     = 16
	defaultUpstreamMaxInflightTotal = 64
)

// UpstreamInflightTotalFor is the default cap on artifact calls open at once
// on a replica whose Go memory limit is memLimit bytes, as
// debug.SetMemoryLimit(-1) reports it: as many fills as take half the limit,
// at least 16, and 64 when no limit is set.
func UpstreamInflightTotalFor(memLimit int64) int {
	if memLimit == math.MaxInt64 {
		return defaultUpstreamMaxInflightTotal
	}
	return int(max(minUpstreamMaxInflightTotal, memLimit/2/fillHeapBytes))
}

// upstreamTotalKey is the slot key of the replica-wide artifact cap.
const upstreamTotalKey = "total"

// upstreamInflight holds the in-flight caps. Artifact fetches and metadata
// reads have separate slots, so long artifact bodies holding every artifact
// slot never make a metadata read wait. total bounds the artifact calls open
// across every host and tenant, the memory a replica spends on fills;
// metadata reads are not counted in it.
type upstreamInflight struct {
	slots                     *ratelimit.Inflight
	perHost, perTenant, total int
	queueWait                 time.Duration
}

func newUpstreamInflight() upstreamInflight {
	return upstreamInflight{
		slots:     ratelimit.NewInflight(),
		perHost:   defaultUpstreamMaxInflightPerHost,
		perTenant: defaultUpstreamMaxInflightPerTenant,
		total:     UpstreamInflightTotalFor(debug.SetMemoryLimit(-1)),
		queueWait: defaultUpstreamQueueWait,
	}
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
	// whatever was taken.
	releaseTenant, err := c.slots.Acquire(waitCtx, prefix+"tenant:"+principal.TenantID+":"+host, c.perTenant)
	releaseHost, releaseTotal := noRelease, noRelease
	if err == nil {
		releaseHost, err = c.slots.Acquire(waitCtx, prefix+"host:"+host, c.perHost)
	}
	if err == nil {
		releaseTotal, err = c.slots.Acquire(waitCtx, upstreamTotalKey, total)
	}
	release := func() { releaseTotal(); releaseHost(); releaseTenant() }
	g.inflightWait.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("ecosystem", art.Ecosystem), attribute.String("kind", kindLabel)))
	if err == nil {
		return release, nil
	}
	release()
	if ctx.Err() != nil {
		return noRelease, fmt.Errorf("cache: upstream in-flight wait: %w", ctx.Err())
	}
	return noRelease, &ErrUpstreamBusy{Artifact: art, RetryAfter: ceilSecond(c.queueWait)}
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
