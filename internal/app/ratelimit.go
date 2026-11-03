package app

import (
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/invalidation"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/session"
)

// RateLimitBackends bundles every backend Run wires up that's shared
// state across HA replicas — rate limiting and quota tracking, plus
// (despite the name) browser session storage: all three are
// Postgres/in-process by default and Valkey-shared-across-replicas (an
// enterprise capability) behind the exact same KURRA_VALKEY_ADDR check,
// against the exact same connection — see Edition.RateLimit and
// the architecture doc's "Extending kurra" section. Session storage
// joined this bundle rather than getting its own extension point so it
// can share the enterprise edition's one Valkey client instead of opening
// a fourth independent connection pool to the same instance.
//
// TenantTokens/TenantConcurrency/Quota/Health are always non-nil — the
// always-present local/in-process default every build gets regardless
// of license (Quota's is a quota.MemStore-backed Adapter, Health an
// internal/health.MemTracker: both single-instance visibility, free).
// The matching
// *Distributed fields are the Valkey-backed alternative, non-nil only
// when enterprise + KURRA_VALKEY_ADDR is configured — the caller
// (internal/api's checkTenantRateLimit, internal/cache's fetchUpstream
// and Gateway.SelectHealthTracker) picks between the two per request via
// entitlement.FeatureDistributedRuntime, since a single process serves
// organizations on both sides of that license. Deliberately NOT applied
// to UpstreamOption or SessionStore — see FeatureDistributedRuntime's
// own doc for why neither has a per-organization axis to gate.
type RateLimitBackends struct {
	TenantTokens                 ratelimit.Limiter
	TenantConcurrency            ratelimit.Concurrency
	TenantTokensDistributed      ratelimit.Limiter     // nil unless enterprise + configured
	TenantConcurrencyDistributed ratelimit.Concurrency // nil unless enterprise + configured
	UpstreamOption               cache.Option
	Quota                        cache.UpstreamQuota // never nil — see doc above
	QuotaDistributed             cache.UpstreamQuota // nil unless enterprise + configured
	Health                       cache.HealthTracker // never nil — see doc above
	HealthDistributed            cache.HealthTracker // nil unless enterprise + configured
	// SessionStore is always non-nil: Postgres-backed by default (the OSS
	// baseline), Valkey-backed only when
	// enterprise + KURRA_VALKEY_ADDR is configured. Not entitlement-gated
	// — see FeatureDistributedRuntime's doc.
	SessionStore session.Store
	// InvalidationBus carries cache invalidations between instances. Nil
	// unless enterprise + KURRA_VALKEY_ADDR is configured, in which case an
	// instance evicts only its own caches. Not entitlement-gated: like
	// SessionStore it has no per-organization axis.
	InvalidationBus invalidation.Bus
	// FetchLeaser makes replicas agree on who fetches a cold artifact. Nil
	// unless enterprise + KURRA_VALKEY_ADDR is configured, in which case each
	// replica coalesces only its own requests. Not entitlement-gated: it
	// protects the upstream, which has no per-organization axis.
	FetchLeaser cache.FetchLeaser
	// UpstreamPauses shares the windows a throttling upstream opens between
	// replicas, and UpstreamReplicas counts the live replicas a host's
	// cluster-wide cap is divided between; it must not block. Both are nil
	// unless enterprise + KURRA_VALKEY_ADDR is configured, in which case each
	// replica keeps its windows to itself and counts as the only one. Not
	// entitlement-gated, as FetchLeaser.
	UpstreamPauses   cache.PauseSharer
	UpstreamReplicas func() int
	Close            func()
}
