package retention

import (
	"context"

	"github.com/riverqueue/river"
)

// Args is the periodic job's River payload. Empty: every run looks at
// everything that is due.
type Args struct{}

func (Args) Kind() string { return "registries.retention" }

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
