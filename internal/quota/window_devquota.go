//go:build devquota

package quota

import (
	"log/slog"
	"os"
	"time"
)

// windowOverride reads KURRA_DEV_QUOTA_WINDOW (a duration such as "6m"), the
// share window in place of 6 h, so a test run of minutes covers several
// windows. Only a binary built with `-tags devquota` (DEVQUOTA=1) reads it.
func windowOverride() (time.Duration, bool) {
	v := os.Getenv("KURRA_DEV_QUOTA_WINDOW")
	if v == "" {
		return 0, false
	}
	w, err := time.ParseDuration(v)
	if err != nil || w <= 0 {
		slog.Warn("KURRA_DEV_QUOTA_WINDOW is not a positive duration; the share window stays 6h", "value", v)
		return 0, false
	}
	slog.Warn("DEV QUOTA WINDOW: the Docker Hub share window is shortened, never run this build in production", "window", w)
	return w, true
}
