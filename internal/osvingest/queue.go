// Package osvingest is the proactive, ecosystem-agnostic OSV
// (https://osv.dev) sync engine — River jobs that keep internal/osv.Store
// populated ahead of any pull-through traffic. It runs in every edition;
// KURRA_OSV_SYNC_ENABLED=false turns the sync off.
package osvingest

import (
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// uniqueInFlight makes a job unique by args among jobs still waiting or
// running. River's default states also include completed jobs, which stay
// listable for days and would silently drop every insert after the first.
var uniqueInFlight = river.UniqueOpts{
	ByArgs: true,
	ByState: []rivertype.JobState{
		rivertype.JobStateAvailable,
		rivertype.JobStatePending,
		rivertype.JobStateRunning,
		rivertype.JobStateScheduled,
		rivertype.JobStateRetryable,
	},
}

// QueueOSVIngest is a dedicated River queue for this package's jobs,
// kept off river.QueueDefault (internal/jobqueue.defaultQueueMaxWorkers)
// so a large bootstrap archive ingest can never starve latency-sensitive
// jobs (e.g. SBOM generation) sharing the default queue.
const QueueOSVIngest = "osv_ingest"

// Queues is passed as jobqueue.New's extraQueues argument. A small worker cap: ingestion is
// bandwidth/DB-write bound, not CPU bound, and every job kind in this
// package already bounds its own internal concurrency (bootstrap.go,
// delta.go) independently of how many jobs run at once on this queue.
var Queues = map[string]river.QueueConfig{
	QueueOSVIngest: {MaxWorkers: 4},
}
