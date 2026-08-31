//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// newRateLimitBackends is always in-process in the OSS build —
// HA/shared-state rate limiting across replicas is an enterprise
// capability. See the enterprise-tagged twin of this file.
func newRateLimitBackends(cfg config.Config) rateLimitBackends {
	slog.Info("rate limiting is in-process only — each replica enforces its own view")
	return rateLimitBackends{
		TenantTokens:      ratelimit.NewTokenBucket(),
		TenantConcurrency: ratelimit.NewConcurrencyLimiter(),
		UpstreamOption:    cache.WithUpstreamRateLimit(cfg.UpstreamRateLimit, cfg.UpstreamRateBurst),
		Quota:             nil,
		Close:             func() {},
	}
}
