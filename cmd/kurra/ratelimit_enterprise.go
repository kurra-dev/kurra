//go:build enterprise

package main

import (
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/uptrace/bun"

	fetchleasevalkey "github.com/kurra-dev/kurra/enterprise/fetchlease/valkey"
	healthvalkey "github.com/kurra-dev/kurra/enterprise/health/valkey"
	invalidationvalkey "github.com/kurra-dev/kurra/enterprise/invalidation/valkey"
	quotavalkey "github.com/kurra-dev/kurra/enterprise/quota/valkey"
	enterpriseratelimit "github.com/kurra-dev/kurra/enterprise/ratelimit"
	valkeyrl "github.com/kurra-dev/kurra/enterprise/ratelimit/valkey"
	sessionvalkey "github.com/kurra-dev/kurra/enterprise/session/valkey"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/health"
	"github.com/kurra-dev/kurra/internal/quota"
	"github.com/kurra-dev/kurra/internal/ratelimit"
	rbacpg "github.com/kurra-dev/kurra/internal/rbac/postgres"
	sessionpg "github.com/kurra-dev/kurra/internal/session/postgres"
	tenancypg "github.com/kurra-dev/kurra/internal/tenancy/postgres"
)

// newRateLimitBackends: in-process/Postgres by default, or Valkey-shared
// across every HA replica if KURRA_VALKEY_ADDR is set — see
// enterprise/docs/design/dockerhub-ratelimit-ha.md. One Valkey client
// (one connection pool) backs the upstream limiter, the tenant limiter, Docker Hub quota tracking, and
// the session store, kept out of each other's way by
// enterpriseratelimit.Prefixed (rate limiting) and distinct key prefixes
// (quota, sessions). Read directly from the environment rather than
// internal/config: these settings don't exist in the OSS build, so they
// don't belong in kurra's shared config struct. See the OSS-tagged twin
// of this file.
//
// tenancyStore is a second tenancy.Store construction (main.go already
// built one for Deps.Tenancy) rather than a shared parameter — cheap
// (it's a thin wrapper over database, not a connection of its own) and
// keeps this function's signature matching its OSS twin's shape
// (cfg, database) rather than growing an enterprise-only parameter the
// OSS twin would have to ignore.
func newRateLimitBackends(cfg config.Config, database *bun.DB) rateLimitBackends {
	tenancyStore := tenancypg.New(database, rbacpg.New(database))

	addr := os.Getenv("KURRA_VALKEY_ADDR")
	if addr == "" {
		slog.Info("rate limiting is in-process only, sessions are Postgres-backed (KURRA_VALKEY_ADDR not set) — each replica enforces its own rate-limit view")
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

	vcfg := valkeyrl.Config{
		Addr:        addr,
		Password:    os.Getenv("KURRA_VALKEY_PASSWORD"),
		DB:          envInt("KURRA_VALKEY_DB", 0),
		DialTimeout: envDuration("KURRA_VALKEY_DIAL_TIMEOUT", 50*time.Millisecond),
	}

	// One shared connection pool for every Valkey-backed consumer in this
	// deployment — see valkeyrl.NewClient's doc for why this used to be
	// three (now four, with the session store below) independent pools
	// against the same instance.
	client := valkeyrl.NewClient(vcfg)
	timeout := vcfg.EffectiveDialTimeout()

	tokenBackend := valkeyrl.New(client, timeout)
	concurrencyBackend := valkeyrl.NewConcurrencyLimiter(client, timeout)
	quotaBackend := quotavalkey.New(client, timeout)
	healthBackend := healthvalkey.New(client, timeout, health.DefaultWindow, health.DefaultBucketWidth)
	sessionStore := sessionvalkey.New(client, timeout, tenancyStore)

	slog.Info("rate limiting and sessions are backed by Valkey — shared across HA replicas", "addr", addr)

	return rateLimitBackends{
		// Local defaults, always constructed alongside the Valkey-backed
		// ones below — an org without entitlement.FeatureDistributedRuntime
		// still gets tenant rate limiting/quota tracking, just enforced
		// per-replica rather than shared. See rateLimitBackends' own doc.
		TenantTokens:      ratelimit.NewTokenBucket(),
		TenantConcurrency: ratelimit.NewConcurrencyLimiter(),
		Quota:             quota.Adapter{Store: quota.NewMemStore()},
		Health:            health.NewMemTracker(health.DefaultWindow, health.DefaultBucketWidth),

		TenantTokensDistributed:      enterpriseratelimit.Prefixed("tenant:", tokenBackend),
		TenantConcurrencyDistributed: enterpriseratelimit.PrefixedConcurrency("tenant:", concurrencyBackend),
		QuotaDistributed:             quota.Adapter{Store: quotaBackend},
		HealthDistributed:            healthBackend,

		// Not entitlement-gated — see rateLimitBackends' own doc.
		UpstreamOption: cache.WithUpstreamRateLimitBackend(enterpriseratelimit.Prefixed("upstream:", tokenBackend), cfg.UpstreamRateLimit, cfg.UpstreamRateBurst),
		SessionStore:   sessionStore,
		// Cache invalidations reach every replica, not just the one that
		// handled the change.
		InvalidationBus: invalidationvalkey.New(client, timeout, slog.Default()),
		// One upstream fetch per cold artifact across every replica.
		FetchLeaser: fetchleasevalkey.New(client, timeout),
		Close: func() {
			_ = client.Close()
		},
	}
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
