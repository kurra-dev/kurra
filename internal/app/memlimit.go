package app

import (
	"log/slog"
	"os"
	"runtime/debug"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/memlimit"
)

// configureMemoryLimit sets the Go runtime's soft memory limit from the
// container's memory limit and logs what it did.
func configureMemoryLimit(cfg config.Config) {
	d := memlimit.Apply(os.DirFS("/"), os.Getenv, cfg.MemoryLimitRatio)
	if d.Reason != "" {
		slog.Info("go memory limit not derived from the container", "reason", d.Reason, "limit_bytes", d.Limit)
		return
	}
	slog.Info("go memory limit set from the container's memory limit",
		"limit_bytes", d.Limit, "container_limit_bytes", d.Cgroup, "ratio", cfg.MemoryLimitRatio)
}

// upstreamInflightTotal is the cap on artifact fills open at once on this
// replica: the configured one or, unset, one derived from the Go memory
// limit, so it runs after configureMemoryLimit. It logs the result.
func upstreamInflightTotal(cfg config.Config) int {
	total, source := cfg.UpstreamMaxInflightTotal, "KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL"
	if total == config.UpstreamMaxInflightTotalFromMemory {
		total, source = cache.UpstreamInflightTotalFor(debug.SetMemoryLimit(-1)), "go memory limit"
	}
	slog.Info("upstream in-flight caps per replica",
		"max_inflight_total", total, "total_source", source,
		"max_inflight_per_host", cfg.UpstreamMaxInflightPerHost, "max_inflight_per_tenant", cfg.UpstreamMaxInflightPerTenant)
	return total
}
