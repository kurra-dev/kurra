package osvingest

import (
	"time"

	"github.com/kurra-dev/kurra/internal/osv"
)

// maxBootstrapBackoff caps the wait between bootstrap attempts, so an
// ecosystem that cannot be fetched is retried about daily.
const maxBootstrapBackoff = 24 * time.Hour

// staleMarker is BootstrapAttemptedAt for an ecosystem that already has a
// full import but needs another (its delta backlog outgrew catching up).
// Any attempt time on a bootstrapped ecosystem means a re-import is wanted,
// because a successful bootstrap clears it; this one is long past, so the
// backoff has already elapsed and the next tick enqueues the job.
var staleMarker = time.Unix(1, 0).UTC()

// bootstrapBackoff is the wait after the given number of failed attempts:
// one hour, doubling, capped.
func bootstrapBackoff(failures int) time.Duration {
	if failures < 0 {
		failures = 0
	}
	if failures >= 5 {
		return maxBootstrapBackoff
	}
	return min(time.Hour<<failures, maxBootstrapBackoff)
}

// needsBootstrap reports an enabled ecosystem that has no full import, or was
// flagged for a new one. It gets no delta sync until that completes.
func needsBootstrap(s osv.SyncState) bool {
	return s.LastFullSyncAt.IsZero() || !s.BootstrapAttemptedAt.IsZero()
}

// bootstrapDue reports whether the backoff since the last attempt has
// elapsed. Reconcile and the coordinator share it, so a restart cannot skip
// the wait.
func bootstrapDue(s osv.SyncState, now time.Time) bool {
	return !now.Before(s.BootstrapAttemptedAt.Add(bootstrapBackoff(s.BootstrapFailures)))
}
