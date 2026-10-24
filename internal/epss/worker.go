package epss

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

const (
	// workerTimeout lifts River's one-minute default; a run downloads a few MB
	// and applies a single large transaction.
	workerTimeout = 15 * time.Minute
	// bookkeepingTimeout bounds the state writes made after a run has failed
	// or been cancelled, on a context that outlives the job's.
	bookkeepingTimeout = 10 * time.Second
)

// SyncArgs is the sync job. It has no arguments in normal use.
type SyncArgs struct {
	// Force skips the freshness gate and the row-count floor. The feed is
	// still validated. The periodic job never sets it.
	Force bool `json:"force,omitempty"`
}

func (SyncArgs) Kind() string { return "epss.sync" }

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

// SyncWorker downloads, validates and applies the EPSS feed.
type SyncWorker struct {
	river.WorkerDefaults[SyncArgs]

	Store   Store
	Client  *Client
	Metrics *Metrics
	Logger  *slog.Logger
	// Now and TempDir are overridable by tests.
	Now     func() time.Time
	TempDir string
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

func (w *SyncWorker) Work(ctx context.Context, job *river.Job[SyncArgs]) error {
	w.bookkeep(ctx, "record attempt", func(ctx context.Context) error {
		return w.Store.RecordAttempt(ctx, w.now())
	})
	err := w.sync(ctx, job.Args.Force)
	if err != nil {
		w.Metrics.run(ctx, resultFailed)
		w.logger().WarnContext(ctx, "epss: sync failed", "err", err)
		w.bookkeep(ctx, "record failure", func(ctx context.Context) error {
			return w.Store.RecordFailure(ctx, w.now(), err.Error())
		})
	}
	return err
}

// bookkeep runs a best-effort state write on a context that survives the job's
// own cancellation, so a failed or cancelled run still leaves its mark.
func (w *SyncWorker) bookkeep(ctx context.Context, what string, fn func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	if err := fn(ctx); err != nil {
		w.logger().WarnContext(ctx, "epss: could not "+what, "err", err)
	}
}

func (w *SyncWorker) sync(ctx context.Context, force bool) error {
	started := w.now()
	state, err := w.Store.GetState(ctx)
	if err != nil {
		return fmt.Errorf("epss: load sync state: %w", err)
	}

	if !force {
		date, ok, err := w.Client.FeedDate(ctx)
		if err != nil {
			return err
		}
		if ok {
			proceed, err := Gate(state, date, false, func() (int, error) { return w.Store.ScoredCount(ctx) })
			if err != nil {
				return fmt.Errorf("epss: check gate: %w", err)
			}
			if !proceed {
				return w.noop(ctx, "feed has not advanced", date)
			}
		}
	}

	dir, err := os.MkdirTemp(w.TempDir, "kurra-epss-")
	if err != nil {
		return fmt.Errorf("epss: create spool dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	spool, err := w.Client.Download(ctx, dir)
	if err != nil {
		return err
	}

	feed, err := w.validate(ctx, spool, state, force)
	if err != nil {
		return err
	}

	r, err := Open(spool, w.now())
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	res, err := w.Store.Apply(ctx, feed, force, r.Rows())
	if err != nil {
		return err
	}
	switch {
	case res.LockHeld:
		w.Metrics.run(ctx, resultSkipped)
		w.logger().InfoContext(ctx, "epss: another sync is applying, nothing to do")
		return nil
	case res.Skipped:
		return w.noop(ctx, "feed has not advanced", feed.ScoreDate)
	}
	w.Metrics.run(ctx, resultApplied)
	w.logger().InfoContext(ctx, "epss: sync applied",
		"score_date", feed.ScoreDate.Format(time.DateOnly), "model_version", feed.ModelVersion,
		"rows", res.Rows, "changed", res.Changed, "duplicates", res.Duplicates,
		"duration", w.now().Sub(started))
	return nil
}

// noop records a run that found nothing newer as a success.
func (w *SyncWorker) noop(ctx context.Context, why string, date time.Time) error {
	if err := w.Store.RecordNoop(ctx, w.now()); err != nil {
		return fmt.Errorf("epss: record check: %w", err)
	}
	w.Metrics.run(ctx, resultNoop)
	w.logger().InfoContext(ctx, "epss: sync not needed", "reason", why, "feed_date", date.Format(time.DateOnly))
	return nil
}

// validate reads the whole spooled feed without writing anything: the gzip
// checksum at its end, the header, the unusable-row ratio, and (unless
// forced) the row-count floor against the previous run.
func (w *SyncWorker) validate(ctx context.Context, spool string, state State, force bool) (Header, error) {
	r, err := Open(spool, w.now())
	if err != nil {
		return Header{}, err
	}
	defer func() { _ = r.Close() }()
	for _, err := range r.Rows() {
		if err != nil {
			return Header{}, err
		}
	}
	if r.BadRows() > 0 {
		w.Metrics.bad(ctx, r.BadRows())
		w.logger().WarnContext(ctx, "epss: feed has unusable rows", "bad", r.BadRows(), "rows", r.RowCount(), "samples", r.BadSamples())
	}
	if r.RowCount() == 0 {
		return Header{}, errors.New("epss: feed has no rows")
	}
	if floor := RowFloor(state.RowCount); !force && r.RowCount() < floor {
		return Header{}, fmt.Errorf("epss: feed has %d rows, under the %d floor (half of the previous %d); run with force to accept it",
			r.RowCount(), floor, state.RowCount)
	}
	return r.Header(), nil
}
