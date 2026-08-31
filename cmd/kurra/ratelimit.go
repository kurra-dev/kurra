package main

import (
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// rateLimitBackends bundles every rate-limit/quota backend main wires up.
// In-process by default; Valkey-shared-across-replicas (an enterprise
// capability) if configured — see newRateLimitBackends's _oss.go/
// _enterprise.go twins and the architecture doc's "Extending kurra"
// section.
type rateLimitBackends struct {
	TenantTokens      ratelimit.Limiter
	TenantConcurrency ratelimit.Concurrency
	UpstreamOption    cache.Option
	Quota             cache.UpstreamQuota // nil unless enterprise + configured
	Close             func()
}
