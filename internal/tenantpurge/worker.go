package tenantpurge

import (
	"context"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Args is the job's River payload. Empty: every run finishes every marked
// tenant. The admin request inserts one to start a purge at once; the
// periodic insert is the fallback that finds a purge nobody started, or one
// that a restart interrupted.
type Args struct{}

func (Args) Kind() string { return "tenants.purge" }

// InsertOpts keeps one run waiting at a time and allows 3 attempts: the
// next periodic run picks up the same work anyway. A finished run does not
// count as a duplicate, or a request just after one would be dropped.
func (Args) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
				rivertype.JobStateScheduled, rivertype.JobStateRetryable,
			},
		},
	}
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

// Timeout leaves room for a tenant with a very large number of objects;
// River's default is one minute.
func (w *Worker) Timeout(*river.Job[Args]) time.Duration { return 6 * time.Hour }
