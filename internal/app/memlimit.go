package app

import (
	"log/slog"
	"os"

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
