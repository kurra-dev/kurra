package app

import (
	"context"
	"fmt"
	"time"

	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
	"github.com/kurra-dev/kurra/internal/osvingest"
)

// deltaSyncCoordinatorInterval is how often
// osvingest.DeltaSyncCoordinatorWorker fans out delta-sync jobs for every
// currently-enabled ecosystem. Fixed: an hourly cadence matching OSV's own
// update frequency needs no per-deployment tuning.
const deltaSyncCoordinatorInterval = time.Hour

// newOSVIngestExtension wires up the background OSV sync engine — see
// osvingest's package doc. store is the osv.Store on the bounded ingestion
// pool, so bulk writes cannot take connections from request handling;
// readers keep using the main store.
//
// The workers are registered whether or not syncing is enabled, so a queued
// job of these kinds never fails as unknown. Before the shared client starts,
// osvingest.Reconcile enables every supported ecosystem and the extra
// families when enabled is true and disables them all otherwise, auditing
// each change as an operator action. changes, when set, hears what every
// sync batch wrote.
//
// Registers osvingest.Queues, with workers jobs at once, so these jobs never
// contend with river.QueueDefault's workers.
func newOSVIngestExtension(
	reg *jobqueue.Registry,
	store osv.Store,
	enabled bool,
	workers int,
	extra []string,
	changes osvingest.ChangeListener,
	auditLogger *audit.Logger,
	meters metric.MeterProvider,
) error {
	if meters == nil {
		meters = metricnoop.NewMeterProvider()
	}
	metrics, err := osvingest.NewMetrics(meters, store)
	if err != nil {
		return fmt.Errorf("osv ingest metrics: %w", err)
	}

	reg.AddQueues(osvingest.Queues(workers))
	jobqueue.Register(reg, &osvingest.BootstrapWorker{Store: store, Metrics: metrics, Changes: changes})
	jobqueue.Register(reg, &osvingest.DeltaSyncWorker{Store: store, Metrics: metrics, Changes: changes})
	jobqueue.Register(reg, &osvingest.DeltaSyncCoordinatorWorker{Store: store, Enqueuer: reg.Enqueuer()})
	reg.AddPeriodic(deltaSyncCoordinatorInterval, func() river.JobArgs { return osvingest.DeltaSyncCoordinatorArgs{} })

	reg.BeforeStart(func(ctx context.Context) error {
		if err := osvingest.Reconcile(ctx, store, reg.Enqueuer(), auditLogger, enabled, extra); err != nil {
			return fmt.Errorf("reconcile osv sync: %w", err)
		}
		return nil
	})
	return nil
}
