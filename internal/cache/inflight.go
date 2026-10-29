package cache

import (
	"context"
	"fmt"
	"io"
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
// A call stays open until its response body is read to its end or closed, so
// these bound what the upstream is actually serving, which a rate of request
// starts does not once bodies take seconds.
const (
	defaultUpstreamMaxInflightPerHost   = 64
	defaultUpstreamMaxInflightPerTenant = 16
	defaultUpstreamQueueWait            = 5 * time.Second
)

// upstreamInflight holds the in-flight caps. Artifact fetches and metadata
// reads have separate slots, so long artifact bodies holding every artifact
// slot never make a metadata read wait.
type upstreamInflight struct {
	slots              *ratelimit.Inflight
	perHost, perTenant int
	queueWait          time.Duration
}

func newUpstreamInflight() upstreamInflight {
	return upstreamInflight{
		slots:     ratelimit.NewInflight(),
		perHost:   defaultUpstreamMaxInflightPerHost,
		perTenant: defaultUpstreamMaxInflightPerTenant,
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

// acquireUpstreamSlot takes a slot of kind under the tenant's cap toward the
// upstream, then under the host's, so a tenant queueing behind its own cap
// holds none of the host's. It returns the release, never nil, or
// ErrUpstreamBusy once the queue wait runs out.
func (g *Gateway) acquireUpstreamSlot(ctx context.Context, kind UpstreamKind, principal auth.Principal, art registry.Artifact, adapter registry.Adapter) (func(), error) {
	c := g.inflightCaps
	if c.perHost <= 0 && c.perTenant <= 0 {
		return noRelease, nil
	}
	host := upstreamHostKey(art, adapter)
	prefix, kindLabel := "", "artifact"
	if kind == UpstreamMetadata {
		prefix, kindLabel = "meta:", "metadata"
	}

	start := time.Now()
	waitCtx, cancel := context.WithTimeout(ctx, c.queueWait)
	defer cancel()
	releaseTenant, err := c.slots.Acquire(waitCtx, prefix+"tenant:"+principal.TenantID+":"+host, c.perTenant)
	var releaseHost func()
	if err == nil {
		if releaseHost, err = c.slots.Acquire(waitCtx, prefix+"host:"+host, c.perHost); err != nil {
			releaseTenant()
		}
	}
	g.inflightWait.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("ecosystem", art.Ecosystem), attribute.String("kind", kindLabel)))
	switch {
	case err == nil:
		return func() { releaseHost(); releaseTenant() }, nil
	case ctx.Err() != nil:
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
