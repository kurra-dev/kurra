package cache

import (
	"context"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/auth"
	"github.com/kurra-dev/kurra/internal/netguard"
	"github.com/kurra-dev/kurra/internal/registry"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// UpstreamCall describes one request kurra makes to an upstream on a tenant's
// behalf. Every such request goes through CallUpstream, so the protections
// that stand between kurra and an upstream are applied the same way wherever
// the request comes from.
type UpstreamCall struct {
	Principal auth.Principal
	Artifact  registry.Artifact
	Adapter   registry.Adapter

	// Kind is the rate-limit budget the call spends: an artifact fetch (the
	// zero value) or a metadata read.
	Kind UpstreamKind

	// Throttled applies the upstream's backoff window and known quota before
	// the request, and feeds its outcome back into the window. A request to
	// an upstream that does not throttle can leave it off.
	Throttled bool

	// Anonymous skips resolving the mirror's credential, for an adapter that
	// cannot attach one.
	Anonymous bool

	// Waiters, when set, is how many requests wait on the call's result, as
	// a cold fill counts its subscribers; nil counts as one. A queued call
	// nobody waits on any more stands aside for other tenants' calls.
	Waiters *atomic.Int32

	// holdsSlot is whether the caller already holds a slot of the call's
	// kind toward its host while it makes the call.
	holdsSlot bool

	// quotaProbe is a request that only reads a quota held at nothing left
	// (probeQuota), so the hold does not refuse it.
	quotaProbe bool
}

// CallUpstream runs do against an upstream under the gateway's protections,
// in this order: the tenant's organization is tagged on the context (for the
// private-network allowlist at dial time); for a Throttled call, the backoff
// window and the known quota are checked, so an upstream that asked to be left
// alone is not contacted; the mirror's credential is resolved, and a
// configured credential that cannot be resolved fails the call rather than
// going out anonymously; the credential's rate limit is waited on; a slot is
// taken under the in-flight caps and held until do returns; the tenant's rate
// limit and the host's rate ceiling are waited on if they had no token before
// the slot; do runs; and, for a Throttled call, a throttling answer opens the
// backoff window and a success closes it. How do's request ended is reported
// for the host's state. A call refused a slot gives its tokens back.
//
// do receives the context to use (carrying the quota observer) and the
// credential, nil when the mirror has none. What do returns must not stream
// from the upstream after it returns: the slot is already given back.
func CallUpstream[T any](ctx context.Context, g *Gateway, call UpstreamCall, do func(ctx context.Context, cred *registry.Credential) (T, error)) (T, error) {
	v, release, sent, err := callUpstream(ctx, g, call, do)
	release()
	if sent {
		g.observeHost(ctx, call, err)
	}
	return v, err
}

// callUpstream is CallUpstream that hands the in-flight slot to the caller,
// for a response that keeps streaming after do returns, and leaves reporting
// the host's outcome to it: sent reports whether do ran. release is never
// nil.
func callUpstream[T any](ctx context.Context, g *Gateway, call UpstreamCall, do func(ctx context.Context, cred *registry.Credential) (T, error)) (_ T, release func(), sent bool, _ error) {
	ctx, cred, release, err := g.beforeUpstream(ctx, call)
	if err != nil {
		var zero T
		return zero, release, false, err
	}
	handed := false
	defer func() {
		if !handed {
			release() // do panicked
		}
	}()
	v, err := do(ctx, cred)
	if call.Throttled {
		g.observeUpstream(call.Principal.TenantID, call.Artifact, call.Adapter, err)
	}
	handed = true
	return v, release, true, err
}

// beforeUpstream is everything CallUpstream does before the request itself,
// and returns the in-flight slot's release, never nil. A caller that makes
// the request somewhere it cannot wrap (an adapter's own content verifier
// asking for a credential lazily) uses it directly, releases the slot once
// that request is over, and reports the outcome itself if it can.
//
// A metadata read made while serving a cache hit takes the host's hit lane
// instead of a slot, and its tokens only if they are there now.
func (g *Gateway) beforeUpstream(ctx context.Context, call UpstreamCall) (context.Context, *registry.Credential, func(), error) {
	p, art, adapter := call.Principal, call.Artifact, call.Adapter
	ctx = netguard.ContextWithOrgID(ctx, p.OrganizationID)
	ctx = registry.WithTenantID(ctx, p.TenantID)
	if call.Kind == UpstreamMetadata {
		// A metadata body is read whole inside the call; an artifact body is
		// watched by withIdleTimeout as it streams.
		ctx = registry.WithBodyIdleTimeout(ctx, durationOrNegative(g.upstreamIdleTimeout, defaultUpstreamIdleTimeout))
	}

	if call.Throttled {
		if err := g.checkBackoff(p.TenantID, art, adapter); err != nil {
			return ctx, nil, noRelease, err
		}
		var err error
		if ctx, err = g.checkQuota(ctx, call); err != nil {
			return ctx, nil, noRelease, err
		}
	}
	host := upstreamHostKey(art, adapter)
	if call.Kind == UpstreamMetadata && onHitLane(ctx) {
		if lane := g.inflightCaps.hitLane(host); lane > 0 {
			return g.beforeHitLane(ctx, call, host, lane)
		}
	}
	// The credential is resolved before the rate limit: its own limit is the
	// first bucket the call waits on, and one that cannot be resolved spends
	// no token.
	var resolved *upstreamcred.Resolved
	var cred *registry.Credential
	if !call.Anonymous {
		var err error
		if resolved, cred, err = g.lookupCredential(ctx, p, art); err != nil {
			return ctx, nil, noRelease, err
		}
	}
	own := credentialBudgetOf(resolved)
	lb := g.limiter.bucketsFor(call.Kind, p.TenantID, g.upstreamRateKey(art, adapter), host, own)
	if call.holdsSlot && lb.ownKey != "" && g.inflightCaps.capped(call.Kind, host) {
		g.slotHeldWaiting.Add(ctx, 1, metric.WithAttributes(tenantAttr(p.TenantID)))
	}
	// The credential's token comes before the slot, so no slot is held
	// waiting for it. The tenant's and the ceiling's are taken before the slot
	// only if they are there now, and otherwise waited for once the call holds
	// one, so a tenant's and a host's tokens go out in the dispatcher's order.
	// A tenant waiting on its own bucket holds no ceiling token. A call
	// refused a slot gives its tokens back, so a token is only spent on a call
	// that goes out.
	bound, start := g.upstreamWaitBound(), time.Now()
	err := g.waitUpstreamBounded(ctx, p.TenantID, art, bound, func(ctx context.Context) error { return g.limiter.waitOwn(ctx, lb) })
	waited := time.Since(start)
	if err != nil {
		g.recordRateLimitWait(ctx, p.TenantID, art, waited)
		return ctx, nil, noRelease, err
	}
	tenant := g.limiter.allowTenant(lb)
	ceiling := tenant && g.limiter.allowCeiling(lb)
	release, err := g.acquireUpstreamSlot(ctx, call, host)
	if err != nil {
		g.limiter.refundCall(lb, tenant, ceiling)
		g.recordRateLimitWait(ctx, p.TenantID, art, waited)
		return ctx, nil, noRelease, err
	}
	handed := false
	defer func() {
		if !handed {
			release()
		}
	}()
	if !ceiling {
		start = time.Now()
		err = g.waitUpstreamBounded(ctx, p.TenantID, art, bound, func(ctx context.Context) error {
			if !tenant {
				if err := g.limiter.waitTenant(ctx, lb); err != nil {
					return err
				}
				tenant = true
			}
			return g.limiter.waitCeiling(ctx, lb)
		})
		waited += time.Since(start)
		if err != nil {
			g.limiter.refundCall(lb, tenant, false)
			g.recordRateLimitWait(ctx, p.TenantID, art, waited)
			return ctx, nil, noRelease, err
		}
	}
	g.recordRateLimitWait(ctx, p.TenantID, art, waited)
	if cred != nil {
		g.markCredentialUsed(p, art)
	}
	handed = true
	return ctx, cred, release, nil
}

func noRelease() {}
