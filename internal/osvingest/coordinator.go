package osvingest

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
)

// DeltaSyncCoordinatorArgs is the hourly river.PeriodicJob payload. Fans out one job per
// currently-enabled ecosystem rather than parameterizing the periodic job
// itself, so an ecosystem enabled by any replica's startup reconciliation
// is picked up on the next hourly tick.
type DeltaSyncCoordinatorArgs struct{}

func (DeltaSyncCoordinatorArgs) Kind() string { return "osv.delta_sync_coordinator" }

// InsertOpts sets MaxAttempts: 3 — same "next tick supersedes a failed
// one anyway" reasoning as DeltaSyncArgs.
func (DeltaSyncCoordinatorArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3, Queue: QueueOSVIngest}
}

// DeltaSyncCoordinatorWorker runs DeltaSyncCoordinatorArgs as a real
// River job.
type DeltaSyncCoordinatorWorker struct {
	river.WorkerDefaults[DeltaSyncCoordinatorArgs]

	Store osv.Store
	// Enqueuer is the narrow jobqueue.Enqueuer seam, not a concrete
	// *river.Client.
	Enqueuer jobqueue.Enqueuer

	// now is overridable by tests; nil means time.Now.
	now func() time.Time
}

var _ river.Worker[DeltaSyncCoordinatorArgs] = (*DeltaSyncCoordinatorWorker)(nil)

// Work enqueues, for each enabled ecosystem, a bootstrap when it needs one
// and its backoff has elapsed, otherwise a delta sync. An ecosystem that needs
// a bootstrap never gets a delta, due or not.
func (w *DeltaSyncCoordinatorWorker) Work(ctx context.Context, _ *river.Job[DeltaSyncCoordinatorArgs]) error {
	ecosystems, err := w.Store.ListEnabledEcosystems(ctx)
	if err != nil {
		return fmt.Errorf("osvingest: coordinator: list enabled ecosystems: %w", err)
	}

	now := time.Now()
	if w.now != nil {
		now = w.now()
	}
	for _, eco := range ecosystems {
		// A family with a feed of its own is synced by its own job.
		if !osv.FromOSVDev(eco) {
			continue
		}
		state, ok, err := w.Store.GetSyncState(ctx, eco)
		if err != nil {
			return fmt.Errorf("osvingest: coordinator: load sync state for %s: %w", eco, err)
		}
		if !ok {
			continue
		}
		var args river.JobArgs = DeltaSyncArgs{Ecosystem: eco}
		if needsBootstrap(state) {
			if !bootstrapDue(state, now) {
				continue
			}
			args = BootstrapArgs{Ecosystem: eco}
		}
		res, err := w.Enqueuer.Insert(ctx, args, nil)
		if err != nil {
			return fmt.Errorf("osvingest: coordinator: enqueue %s for %s: %w", args.Kind(), eco, err)
		}
		if res != nil && res.UniqueSkippedAsDuplicate {
			slog.DebugContext(ctx, "osvingest: coordinator: job already queued or running, insert skipped", "kind", args.Kind(), "ecosystem", eco)
		}
	}
	return nil
}
