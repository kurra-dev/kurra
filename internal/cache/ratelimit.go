package cache

import (
	"context"

	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/upstreamcred"
)

// defaultUpstreamRate and defaultUpstreamBurst are the token-bucket
// parameters of each of a tenant's two budgets per upstream (artifacts and
// metadata, see UpstreamKind) when a Gateway isn't given explicit limits —
// see WithUpstreamRateLimit and WithUpstreamMetadataRateLimit. The in-flight
// caps (see upstreamInflight) are what bound the load on an upstream; this
// rate is a politeness ceiling on top, for calls too short for the caps to
// bound: a tenant's 32 slots, half a host, reach 200 starts a second only
// with calls under 160 ms, such as 304 revalidations, so the rate holds back
// a client spraying tiny requests and stays out of the way of real downloads.
const (
	defaultUpstreamRate  = 200.0
	defaultUpstreamBurst = 400.0
)

// UpstreamKind says which of a tenant's budgets toward an upstream a call
// spends. Each has its own buckets, so a burst of metadata revalidations
// cannot starve cold artifact fetches of upstream calls, nor the reverse.
type UpstreamKind int

const (
	// UpstreamArtifact is a fetch of an artifact's bytes.
	UpstreamArtifact UpstreamKind = iota
	// UpstreamMetadata is a read of what the upstream says about a package: a
	// metadata document or index, an existence probe, a digest, release-time
	// or signing-key lookup.
	UpstreamMetadata
)

type upstreamBudget struct{ rate, burst float64 }

// upstreamLimiter adapts a ratelimit.Limiter's per-call rate/burst API to
// Gateway's needs: every upstream shares one fixed policy per UpstreamKind
// (only bucket state differs per key), so this just closes over those
// policies and always passes them through. backend defaults to an in-memory
// ratelimit.TokenBucket; WithUpstreamRateLimitBackend swaps in a distributed
// one so every HA replica shares the same upstream budget instead of each
// enforcing its own — a distributed backend is an enterprise-only
// capability, see the architecture doc's "Extending kurra" section.
type upstreamLimiter struct {
	backend ratelimit.Limiter
	budgets [2]upstreamBudget // by UpstreamKind
	// metadataSet is whether the metadata budget was configured on its own,
	// so a later WithUpstreamRateLimit leaves it alone.
	metadataSet bool
	// ceilings replaces the shared ceiling of each budget toward a host, by
	// canonical host key (see WithUpstreamHostLimits).
	ceilings map[string]upstreamBudget
}

func newUpstreamLimiter(rate, burst float64) *upstreamLimiter {
	l := &upstreamLimiter{}
	l.configure(ratelimit.NewTokenBucket(), rate, burst)
	return l
}

// configure sets the backend and the artifact budget, and the metadata budget
// too unless it was set on its own.
func (l *upstreamLimiter) configure(backend ratelimit.Limiter, rate, burst float64) {
	l.backend = backend
	l.budgets[UpstreamArtifact] = upstreamBudget{rate, burst}
	if !l.metadataSet {
		l.budgets[UpstreamMetadata] = upstreamBudget{rate, burst}
	}
}

func (l *upstreamLimiter) configureMetadata(rate, burst float64) {
	l.budgets[UpstreamMetadata] = upstreamBudget{rate, burst}
	l.metadataSet = true
}

// globalCeilingFactor scales the per-tenant policy up to the shared
// per-upstream ceiling that bounds all tenants combined.
const globalCeilingFactor = 4

// credentialBudget is an upstream credential's own limit on the calls made
// with it, from every mirror that uses it, artifacts and metadata alike. The
// zero value is none.
type credentialBudget struct {
	id    string
	limit upstreamBudget
}

// credentialBudgetOf is the budget of the credential a call resolved; nil
// (an anonymous call) and a credential without a limit have none.
func credentialBudgetOf(cred *upstreamcred.Resolved) credentialBudget {
	if cred == nil || cred.UpstreamRateLimit == nil || cred.UpstreamRateLimit.RequestsPerSecond <= 0 {
		return credentialBudget{}
	}
	l := cred.UpstreamRateLimit
	return credentialBudget{id: cred.ID, limit: upstreamBudget{l.RequestsPerSecond, float64(l.Burst)}}
}

// limiterBuckets are the three buckets one call spends a token of, narrowest
// first: the credential's own (none without one), the tenant's of the kind
// toward the upstream, and the shared ceiling of the kind toward it.
// hostCeiling is whether the ceiling is the host's own.
type limiterBuckets struct {
	ownKey, tenantKey, ceilingKey string
	own, tenant, ceiling          upstreamBudget
	hostCeiling                   bool
}

// bucketsFor is the buckets of a call of kind from tenantID toward upstream
// (the rate key) at host (its canonical host key).
func (l *upstreamLimiter) bucketsFor(kind UpstreamKind, tenantID, upstream, host string, own credentialBudget) limiterBuckets {
	b, tenantKey, ceilingKey := l.budgets[UpstreamArtifact], "tenant:"+tenantID+":"+upstream, upstream
	if kind == UpstreamMetadata {
		b, tenantKey, ceilingKey = l.budgets[UpstreamMetadata], "meta:"+tenantKey, "meta:"+ceilingKey
	}
	ceiling := upstreamBudget{b.rate * globalCeilingFactor, b.burst * globalCeilingFactor}
	c, hostCeiling := l.ceilings[host]
	if hostCeiling {
		ceiling = c
	}
	lb := limiterBuckets{tenantKey: tenantKey, ceilingKey: ceilingKey, tenant: b, ceiling: ceiling, own: own.limit, hostCeiling: hostCeiling}
	if own.id != "" {
		lb.ownKey = "credential:" + own.id
	}
	return lb
}

// Wait blocks until the credential's own bucket (when own has one) has a
// token, then tenantID's bucket of kind for upstream, then the shared
// per-upstream ceiling of kind, or ctx is done first. The narrowest bucket
// goes first, so calls queueing on a credential's limit don't hold their
// tenant's tokens and a tenant queueing on its budget doesn't hold ceiling
// tokens: one saturating its bucket can't make the others wait. When a later
// bucket refuses, the earlier ones' tokens are given back if the backend can
// take them (ratelimit.Refunder). A turn that comes after ctx's deadline is
// refused at once (ratelimit.WaitTooLongError). rate <= 0 disables the tenant
// and ceiling buckets; the credential's own still applies, so it only ever
// lowers what is sent. host's own ceiling, when set, replaces the shared one.
func (l *upstreamLimiter) Wait(ctx context.Context, kind UpstreamKind, tenantID, upstream, host string, own credentialBudget) error {
	lb := l.bucketsFor(kind, tenantID, upstream, host, own)
	if err := l.waitOwn(ctx, lb); err != nil {
		return err
	}
	if err := l.waitTenant(ctx, lb); err != nil {
		l.refundCall(lb, false, false)
		return err
	}
	if err := l.waitCeiling(ctx, lb); err != nil {
		l.refundCall(lb, true, false)
		return err
	}
	return nil
}

// waitOwn waits for lb's credential token, when it has a bucket.
func (l *upstreamLimiter) waitOwn(ctx context.Context, lb limiterBuckets) error {
	if lb.ownKey == "" {
		return nil
	}
	return l.backend.Wait(ctx, lb.ownKey, lb.own.rate, lb.own.burst)
}

// waitTenant waits for lb's tenant token.
func (l *upstreamLimiter) waitTenant(ctx context.Context, lb limiterBuckets) error {
	return l.backend.Wait(ctx, lb.tenantKey, lb.tenant.rate, lb.tenant.burst)
}

// waitCeiling waits for lb's ceiling token.
func (l *upstreamLimiter) waitCeiling(ctx context.Context, lb limiterBuckets) error {
	return l.backend.Wait(ctx, lb.ceilingKey, lb.ceiling.rate, lb.ceiling.burst)
}

// allowTenant takes lb's tenant token if it is there now. One that is not is
// waited for once the call holds a slot: the tenant's mirrors and principals
// then get its tokens in the dispatcher's order rather than the order calls
// arrived in.
func (l *upstreamLimiter) allowTenant(lb limiterBuckets) bool {
	if lb.tenant.rate <= 0 {
		return true
	}
	ok, _, _ := l.backend.Allow(lb.tenantKey, lb.tenant.rate, lb.tenant.burst)
	return ok
}

// allowCeiling takes lb's ceiling token if it is there now and the ceiling is
// not the host's own: a host's own ceiling can bind, so its token is waited
// for once the call holds a slot, in the dispatcher's order.
func (l *upstreamLimiter) allowCeiling(lb limiterBuckets) bool {
	if lb.ceiling.rate <= 0 {
		return true
	}
	if lb.hostCeiling {
		return false
	}
	ok, _, _ := l.backend.Allow(lb.ceilingKey, lb.ceiling.rate, lb.ceiling.burst)
	return ok
}

// refundCall gives back the tokens taken for lb: the credential's, and the
// tenant's and the ceiling's when held.
func (l *upstreamLimiter) refundCall(lb limiterBuckets, tenant, ceiling bool) {
	if ceiling {
		l.refund(lb.ceilingKey, lb.ceiling)
	}
	if tenant {
		l.refund(lb.tenantKey, lb.tenant)
	}
	l.refund(lb.ownKey, lb.own)
}

// Allow is Wait that never waits: it takes a token of each bucket only if
// every one has a token now, giving back what it took when a later one has
// none.
func (l *upstreamLimiter) Allow(kind UpstreamKind, tenantID, upstream, host string, own credentialBudget) bool {
	lb := l.bucketsFor(kind, tenantID, upstream, host, own)
	if lb.ownKey != "" {
		if ok, _, _ := l.backend.Allow(lb.ownKey, lb.own.rate, lb.own.burst); !ok {
			return false
		}
	}
	if ok, _, _ := l.backend.Allow(lb.tenantKey, lb.tenant.rate, lb.tenant.burst); !ok {
		l.refund(lb.ownKey, lb.own)
		return false
	}
	if ok, _, _ := l.backend.Allow(lb.ceilingKey, lb.ceiling.rate, lb.ceiling.burst); !ok {
		l.refund(lb.tenantKey, lb.tenant)
		l.refund(lb.ownKey, lb.own)
		return false
	}
	return true
}

// refund gives back a token taken from key under b, if there is a key and the
// backend can take it.
func (l *upstreamLimiter) refund(key string, b upstreamBudget) {
	if key == "" {
		return
	}
	if r, ok := l.backend.(ratelimit.Refunder); ok {
		r.Refund(key, b.rate, b.burst)
	}
}
