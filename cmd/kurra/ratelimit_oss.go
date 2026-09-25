//go:build !enterprise

package main

import (
	"log/slog"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/health"
	"github.com/kurra-dev/kurra/internal/quota"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	sessionpg "github.com/kurra-dev/kurra/internal/session/postgres"
)

// newRateLimitBackends is always in-process/Postgres in the OSS build —
// HA/shared-state rate limiting and session storage across replicas are
// an enterprise capability, so the *Distributed fields stay nil. Quota
// tracking itself is not enterprise-only, though: every build gets
// single-instance visibility via a quota.MemStore-backed Adapter.
func newRateLimitBackends(cfg config.Config, database *bun.DB) rateLimitBackends {
	slog.Info("rate limiting is in-process only — each replica enforces its own view")
	return rateLimitBackends{
		TenantTokens:      ratelimit.NewTokenBucket(),
		TenantConcurrency: ratelimit.NewConcurrencyLimiter(),
		UpstreamOption:    cache.WithUpstreamRateLimit(cfg.UpstreamRateLimit, cfg.UpstreamRateBurst),
		Quota:             quota.Adapter{Store: quota.NewMemStore()},
		Health:            health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth),
		SessionStore:      sessionpg.New(database),
		Close:             func() {},
	}
}
