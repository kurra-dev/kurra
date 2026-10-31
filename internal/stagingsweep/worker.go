package stagingsweep

import (
	"context"

	"github.com/riverqueue/river"
)

// Args is the periodic job's River payload. Empty: every run sweeps every
// tenant.
type Args struct{}

func (Args) Kind() string { return "storage.staging_sweep" }

// InsertOpts allows 3 attempts: a failed run has no waiting caller and the
// next periodic tick picks up the same work anyway.
func (Args) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3}
}

// Worker runs Job as a River job.
type Worker struct {
	river.WorkerDefaults[Args]

	Job *Job
}

var _ river.Worker[Args] = (*Worker)(nil)

func (w *Worker) Work(ctx context.Context, _ *river.Job[Args]) error {
	_, err := w.Job.Run(ctx)
	return err
}

// UploadArgs is the periodic incomplete-upload sweep's River payload. Empty:
// every run sweeps every tenant.
type UploadArgs struct{}

func (UploadArgs) Kind() string { return "storage.upload_sweep" }

// InsertOpts allows 3 attempts, as Args does.
func (UploadArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3}
}

// UploadWorker runs Job.AbortUploads as a River job.
type UploadWorker struct {
	river.WorkerDefaults[UploadArgs]

	Job *Job
}

var _ river.Worker[UploadArgs] = (*UploadWorker)(nil)

func (w *UploadWorker) Work(ctx context.Context, _ *river.Job[UploadArgs]) error {
	_, err := w.Job.AbortUploads(ctx)
	return err
}
