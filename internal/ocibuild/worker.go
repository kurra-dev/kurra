package ocibuild

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/kurra-dev/kurra/internal/jobqueue"
)

const (
	// Queue is the queue build info reads run on. Its own worker cap bounds
	// the upstream reads and memory they take, apart from other jobs.
	Queue = "oci_build_info"

	workerTimeout = 2 * time.Minute
	// waitWindow is how long after a job is enqueued a read that may change
	// shortly (Outcome.Wait) is retried before its outcome is kept.
	waitWindow = 2 * time.Minute
	waitDelay  = 30 * time.Second
	// throttleWindow is how long a job keeps waiting out upstream throttling
	// before it records an error; a later pull asks again.
	throttleWindow = 6 * time.Hour
	// bookkeepingTimeout bounds the row write made after a failure.
	bookkeepingTimeout = 10 * time.Second
)

// Queues is the queue configuration the worker needs.
var Queues = map[string]river.QueueConfig{Queue: {MaxWorkers: 2}}

// FetchArgs is the job that reads one platform image's build info.
type FetchArgs struct {
	TenantID   string `json:"tenant_id"`
	RegistryID string `json:"registry_id"`
	Name       string `json:"name"`
	Digest     string `json:"digest"`
}

func (FetchArgs) Kind() string { return "ocibuild.fetch" }

// JobTenantID scopes the job to its tenant.
func (a FetchArgs) JobTenantID() string { return a.TenantID }

// InsertOpts puts the job on Queue, unique among jobs still to run so pulls
// of the same image while it waits add nothing.
func (FetchArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       Queue,
		MaxAttempts: 5,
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

func (a FetchArgs) key() Key {
	return Key(a)
}

// Worker runs the Reader for a requested row and saves what it found.
type Worker struct {
	river.WorkerDefaults[FetchArgs]

	Store   Store
	Reader  *Reader
	Metrics *Metrics
	Logger  *slog.Logger
	// Now is overridable by tests.
	Now func() time.Time
}

var _ river.Worker[FetchArgs] = (*Worker)(nil)

// Timeout lifts River's one-minute default.
func (w *Worker) Timeout(*river.Job[FetchArgs]) time.Duration { return workerTimeout }

func (w *Worker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Worker) logger() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

func (w *Worker) Work(ctx context.Context, job *river.Job[FetchArgs]) error {
	k := job.Args.key()
	rec, found, err := w.Store.Get(ctx, k)
	if err != nil {
		return err
	}
	// Purged, or read since the job was enqueued.
	if !found || rec.State != StatePending {
		return nil
	}
	age := w.now().Sub(job.CreatedAt)

	out, err := w.Reader.Read(ctx, rec)
	var throttled *ThrottledError
	switch {
	case errors.As(err, &throttled) && age < throttleWindow:
		w.Metrics.snooze(ctx, throttled.Reason)
		return river.JobSnooze(throttled.RetryAfter)
	case err != nil:
		w.Metrics.job(ctx, "failed")
		if job.Attempt < job.MaxAttempts && throttled == nil {
			return err
		}
		w.logger().WarnContext(ctx, "ocibuild: read failed", "name", k.Name, "digest", k.Digest, "err", err)
		// A failure says nothing new about the attestation: what the last
		// read found is kept.
		out = Outcome{State: StateError, Reason: err.Error(), AttestationDigest: rec.AttestationDigest, StatementDigest: rec.StatementDigest}
	case out.Wait && age < waitWindow:
		w.Metrics.snooze(ctx, string(out.State))
		return river.JobSnooze(waitDelay)
	}

	rec.State, rec.Reason, rec.Att = out.State, out.Reason, out.Att
	rec.AttestationDigest, rec.StatementDigest = out.AttestationDigest, out.StatementDigest
	rec.Attempts, rec.ParserVersion, rec.CheckedAt = job.Attempt, ParserVersion, w.now()
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	if err := w.Store.Save(saveCtx, rec); err != nil {
		return err
	}
	w.Metrics.job(ctx, string(out.State))
	return nil
}

// JobEnqueuer asks for a platform image's build info to be read.
type JobEnqueuer interface {
	Enqueue(ctx context.Context, k Key) error
}

// Trigger is the JobEnqueuer the request path uses.
type Trigger struct {
	Enqueuer jobqueue.Enqueuer
}

// Enqueue asks for k's build info to be read.
func (t *Trigger) Enqueue(ctx context.Context, k Key) error {
	_, err := t.Enqueuer.Insert(ctx, FetchArgs(k), nil)
	return err
}
