package main

import (
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	"github.com/kurra-dev/kurra/internal/session"
)

// rateLimitBackends bundles every backend main wires up that's shared
// state across HA replicas — rate limiting and quota tracking, plus
// (despite the name) browser session storage: all three are
// Postgres/in-process by default and Valkey-shared-across-replicas (an
// enterprise capability) behind the exact same KURRA_VALKEY_ADDR check,
// against the exact same connection — see newRateLimitBackends's
// _oss.go/_enterprise.go twins, the session auth design D2, and
// the architecture doc's "Extending kurra" section. Session storage
// joined this bundle rather than getting its own extension point so it
// can share the enterprise twin's one Valkey client instead of opening
// a fourth independent connection pool to the same instance.
type rateLimitBackends struct {
	TenantTokens      ratelimit.Limiter
	TenantConcurrency ratelimit.Concurrency
	UpstreamOption    cache.Option
	Quota             cache.UpstreamQuota // nil unless enterprise + configured
	// SessionStore is always non-nil: Postgres-backed by default (OSS
	// baseline, the session auth design D2), Valkey-backed only when
	// enterprise + KURRA_VALKEY_ADDR is configured.
	SessionStore session.Store
	Close        func()
}
