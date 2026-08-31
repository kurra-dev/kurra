//go:build enterprise

package main

import (
	"log/slog"
	"os"
	"strconv"
	"time"

	enterprisequota "github.com/kurra-dev/kurra/enterprise/quota"
	enterpriseratelimit "github.com/kurra-dev/kurra/enterprise/ratelimit"
	valkeyrl "github.com/kurra-dev/kurra/enterprise/ratelimit/valkey"
	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/ratelimit"
)

// newRateLimitBackends: in-process by default, or Valkey-shared across
// every HA replica if KURRA_VALKEY_ADDR is set — see
// the Docker Hub rate-limit design in enterprise/. One Valkey
// Limiter instance (one connection pool) backs the upstream limiter, the
// tenant limiter, and Docker Hub quota tracking, kept out of each other's
// way by enterpriseratelimit.Prefixed. Read directly from the
// environment rather than internal/config: these settings don't exist in
// the OSS build, so they don't belong in kurra's shared config struct.
// See the OSS-tagged twin of this file.
func newRateLimitBackends(cfg config.Config) rateLimitBackends {
	addr := os.Getenv("KURRA_VALKEY_ADDR")
	if addr == "" {
		slog.Info("rate limiting is in-process only (KURRA_VALKEY_ADDR not set) — each replica enforces its own view")
		return rateLimitBackends{
			TenantTokens:      ratelimit.NewTokenBucket(),
			TenantConcurrency: ratelimit.NewConcurrencyLimiter(),
			UpstreamOption:    cache.WithUpstreamRateLimit(cfg.UpstreamRateLimit, cfg.UpstreamRateBurst),
			Quota:             nil,
			Close:             func() {},
		}
	}

	vcfg := valkeyrl.Config{
		Addr:        addr,
		Password:    os.Getenv("KURRA_VALKEY_PASSWORD"),
		DB:          envInt("KURRA_VALKEY_DB", 0),
		DialTimeout: envDuration("KURRA_VALKEY_DIAL_TIMEOUT", 50*time.Millisecond),
	}
	tokenBackend := valkeyrl.New(vcfg)
	concurrencyBackend := valkeyrl.NewConcurrencyLimiter(vcfg)
	quotaBackend := enterprisequota.NewValkeyStore(enterprisequota.ValkeyConfig{
		Addr:        vcfg.Addr,
		Password:    vcfg.Password,
		DB:          vcfg.DB,
		DialTimeout: vcfg.DialTimeout,
	})

	slog.Info("rate limiting backed by Valkey — shared across HA replicas", "addr", addr)

	return rateLimitBackends{
		TenantTokens:      enterpriseratelimit.Prefixed("tenant:", tokenBackend),
		TenantConcurrency: enterpriseratelimit.PrefixedConcurrency("tenant:", concurrencyBackend),
		UpstreamOption:    cache.WithUpstreamRateLimitBackend(enterpriseratelimit.Prefixed("upstream:", tokenBackend), cfg.UpstreamRateLimit, cfg.UpstreamRateBurst),
		Quota:             enterprisequota.Adapter{Store: quotaBackend},
		Close: func() {
			_ = tokenBackend.Close()
			_ = concurrencyBackend.Close()
			_ = quotaBackend.Close()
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
