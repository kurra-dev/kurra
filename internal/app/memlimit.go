package app

import (
	"log/slog"
	"os"
	"runtime/debug"
	"time"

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

// waitOrOff is a configured wait as a cache option takes it, where zero
// means the default: a configured zero turns the wait off.
func waitOrOff(d time.Duration) time.Duration {
	if d == 0 {
		return -1
	}
	return d
}

// fillPartBytes is the part size a cold fill sends to storage with.
func fillPartBytes(cfg config.Config) int64 {
	return max(cfg.StoragePartSizeBytes, cache.DefaultFillPartBytes)
}

// upstreamInflightTotal is the cap on artifact fills open at once on this
// replica: the configured one or, unset, one derived from the Go memory
// limit, so it runs after configureMemoryLimit. It logs the result.
func upstreamInflightTotal(cfg config.Config) int {
	total, source := cfg.UpstreamMaxInflightTotal, "KURRA_UPSTREAM_MAX_INFLIGHT_TOTAL"
	if total == config.UpstreamMaxInflightTotalFromMemory {
		total, source = cache.UpstreamInflightTotalFor(debug.SetMemoryLimit(-1), fillPartBytes(cfg)), "go memory limit"
	}
	slog.Info("upstream in-flight caps per replica",
		"max_inflight_total", total, "total_source", source,
		"max_inflight_per_host", cfg.UpstreamMaxInflightPerHost, "fair_queuing", cfg.UpstreamFairQueuing,
		"host_limits", len(cfg.UpstreamHostLimits))
	return total
}

// fillDirectMax is the cap on storage-direct fills on this replica: the
// configured one or, unset, one derived from the Go memory limit, so it runs
// after configureMemoryLimit. It logs the result.
func fillDirectMax(cfg config.Config) int {
	n, source := cfg.FillDirectMax, "KURRA_FILL_DIRECT_MAX"
	if n == 0 {
		n, source = cache.StorageDirectFillsFor(debug.SetMemoryLimit(-1), fillPartBytes(cfg)), "go memory limit"
	}
	slog.Info("cold fill limits per replica",
		"direct_max", n, "direct_source", source, "part_workers", cfg.FillPartWorkers, "part_bytes", fillPartBytes(cfg))
	return n
}
