package cache

import (
	"context"

	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// defaultUpstreamRate and defaultUpstreamBurst are the token-bucket
// parameters of each of a tenant's two budgets per upstream (artifacts and
// metadata, see UpstreamKind) when a Gateway isn't given explicit limits —
// see WithUpstreamRateLimit and WithUpstreamMetadataRateLimit. The in-flight
// caps (see upstreamInflight) are what bound the load on an upstream; this
// rate is a politeness ceiling on top, for calls too short for the caps to
// bound: a tenant's 16 slots reach 200 starts a second only with calls under
// 80 ms, such as 304 revalidations, so the rate holds back a client spraying
// tiny requests and stays out of the way of real downloads.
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

// Wait blocks until tenantID has a token of kind for upstream, then until the
// shared per-upstream ceiling of kind does, or ctx is done first. The tenant
// bucket is taken first so a tenant queueing on its own budget doesn't hold
// ceiling tokens, and one tenant saturating its bucket can't make others
// wait; when the ceiling then refuses, the tenant's token is given back if
// the backend can take it (ratelimit.Refunder). A turn that comes after ctx's
// deadline is refused at once (ratelimit.WaitTooLongError). rate <= 0
// disables both.
func (l *upstreamLimiter) Wait(ctx context.Context, kind UpstreamKind, tenantID, upstream string) error {
	b, tenantKey, ceilingKey := l.budgets[UpstreamArtifact], "tenant:"+tenantID+":"+upstream, upstream
	if kind == UpstreamMetadata {
		b, tenantKey, ceilingKey = l.budgets[UpstreamMetadata], "meta:"+tenantKey, "meta:"+ceilingKey
	}
	if err := l.backend.Wait(ctx, tenantKey, b.rate, b.burst); err != nil {
		return err
	}
	if err := l.backend.Wait(ctx, ceilingKey, b.rate*globalCeilingFactor, b.burst*globalCeilingFactor); err != nil {
		if r, ok := l.backend.(ratelimit.Refunder); ok {
			r.Refund(tenantKey, b.rate, b.burst)
		}
		return err
	}
	return nil
}
