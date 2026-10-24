package kev

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

const (
	// workerTimeout lifts River's one-minute default; a run downloads a couple
	// of hundred KB and applies one small transaction, so it is generous.
	workerTimeout = 5 * time.Minute
	// bookkeepingTimeout bounds the state writes made after a run has failed
	// or been cancelled, on a context that outlives the job's.
	bookkeepingTimeout = 10 * time.Second
)

// SyncArgs is the sync job. It has no arguments.
type SyncArgs struct{}

func (SyncArgs) Kind() string { return "kev.sync" }

// InsertOpts sets MaxAttempts 3 (a failed tick has no waiting caller and the
// next one retries within hours) and a uniqueness that counts only jobs still
// queued or running. River's default unique states include completed, which
// would silently drop every insert made without options (the Jobs admin "run
// now") for as long as a finished job is kept.
func (SyncArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable,
				rivertype.JobStatePending,
				rivertype.JobStateRunning,
				rivertype.JobStateScheduled,
				rivertype.JobStateRetryable,
			},
		},
	}
}

// SyncWorker downloads, validates and applies the catalogue.
type SyncWorker struct {
	river.WorkerDefaults[SyncArgs]

	Store   Store
	Client  *Client
	Metrics *Metrics
	Logger  *slog.Logger
	// Now is overridable by tests.
	Now func() time.Time
}

var _ river.Worker[SyncArgs] = (*SyncWorker)(nil)

// Timeout lifts River's one-minute default.
func (w *SyncWorker) Timeout(*river.Job[SyncArgs]) time.Duration { return workerTimeout }

func (w *SyncWorker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *SyncWorker) logger() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

// rejected reports a catalogue that must not be applied. Retrying would
// download the same one, so Work cancels the job instead.
func rejected(err error) bool {
	return errors.Is(err, ErrEmptyCatalogue) || errors.Is(err, ErrRemovalCap) || errors.Is(err, ErrTooManySkipped)
}

func (w *SyncWorker) Work(ctx context.Context, _ *river.Job[SyncArgs]) error {
	w.bookkeep(ctx, "record attempt", func(ctx context.Context) error {
		return w.Store.RecordAttempt(ctx, w.now())
	})
	err := w.sync(ctx)
	if err == nil {
		return nil
	}
	result := resultFailed
	if rejected(err) {
		result = resultRejected
	}
	w.Metrics.run(ctx, result)
	w.logger().WarnContext(ctx, "kev: sync failed", "result", result, "err", err)
	w.bookkeep(ctx, "record failure", func(ctx context.Context) error {
		return w.Store.RecordFailure(ctx, w.now(), err.Error())
	})
	if result == resultRejected {
		return river.JobCancel(err)
	}
	return err
}

// bookkeep runs a best-effort state write on a context that survives the job's
// own cancellation, so a failed or cancelled run still leaves its mark.
func (w *SyncWorker) bookkeep(ctx context.Context, what string, fn func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	if err := fn(ctx); err != nil {
		w.logger().WarnContext(ctx, "kev: could not "+what, "err", err)
	}
}

func (w *SyncWorker) sync(ctx context.Context) error {
	started := w.now()
	feed, err := w.Client.Fetch(ctx)
	if err != nil {
		return err
	}
	if feed.DeclaredCount != feed.Total {
		w.logger().WarnContext(ctx, "kev: the catalogue's count differs from its entries",
			"declared", feed.DeclaredCount, "entries", feed.Total, "catalog_version", feed.CatalogVersion)
	}
	if feed.Skipped > 0 {
		w.logger().WarnContext(ctx, "kev: entries failed validation; nothing will be deleted this run",
			"skipped", feed.Skipped, "entries", feed.Total, "catalog_version", feed.CatalogVersion)
	}
	res, err := w.Store.Apply(ctx, feed, w.now())
	if err != nil {
		return fmt.Errorf("kev: apply catalogue: %w", err)
	}
	if res.OlderCatalogue {
		w.Metrics.run(ctx, resultNoop)
		w.logger().WarnContext(ctx, "kev: the catalogue is older than the one applied; nothing changed",
			"released", feed.DateReleased.Format(time.RFC3339), "catalog_version", feed.CatalogVersion)
		return nil
	}
	w.Metrics.run(ctx, resultApplied)
	w.logger().InfoContext(ctx, "kev: sync applied",
		"catalog_version", feed.CatalogVersion, "released", feed.DateReleased.Format(time.RFC3339),
		"entries", len(feed.Entries), "skipped", feed.Skipped, "changed", res.Changed,
		"added", res.Added, "added_ids", res.AddedIDs,
		"absent", res.Absent, "deleted", res.Deleted, "absent_ids", res.AbsentIDs,
		"duration", w.now().Sub(started))
	return nil
}
