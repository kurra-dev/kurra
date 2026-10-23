package pendingreaper

import (
	"context"

	"github.com/riverqueue/river"
)

// Worker runs Job as a River job of kind A. A is the ecosystem's empty args
// type: it carries the River kind, since the kind is a type-level name.
type Worker[A river.JobArgs] struct {
	river.WorkerDefaults[A]

	Job *Job
}

var _ river.Worker[river.JobArgs] = (*Worker[river.JobArgs])(nil)

func (w *Worker[A]) Work(ctx context.Context, _ *river.Job[A]) error {
	_, err := w.Job.Run(ctx)
	return err
}
