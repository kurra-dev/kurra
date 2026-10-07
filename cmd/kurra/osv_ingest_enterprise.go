//go:build enterprise

package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/enterprise/osvingest"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/entitlement"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/osv"
)

// deltaSyncCoordinatorInterval is how often
// osvingest.DeltaSyncCoordinatorWorker fans out delta-sync jobs for every
// currently-enabled ecosystem. Fixed, not a Config field: it only ever
// fans out to ecosystems the operator configured, and an hourly cadence
// matching OSV's own update frequency needs no per-deployment tuning.
const deltaSyncCoordinatorInterval = time.Hour

// newOSVIngestExtension wires up the proactive OSV background sync
// engine — see enterprise/osvingest's package doc. store is main.go's
// own osv/postgres.Store instance, never a second Store.
//
// Proactive sync is deployment configuration, not an API: before the
// shared client starts, osvingest.Reconcile enables exactly the ecosystems in
// ecosystems (KURRA_OSV_PROACTIVE_ECOSYSTEMS) and disables the rest,
// auditing each change as an operator action. The synced data is shared by
// every organization, so it runs only when the licence covers the whole
// deployment (entitlement.DeploymentHasFeature); the hourly coordinator
// re-checks that on every tick, so a licence that lapses or is revoked
// stops syncing without a restart.
//
// Registers osvingest.Queues so these jobs never contend with
// river.QueueDefault's workers.
func newOSVIngestExtension(
	reg *jobqueue.Registry,
	store osv.Store,
	entitlementChecker entitlement.Checker,
	auditLogger *audit.Logger,
	ecosystems []string,
	logger *slog.Logger,
) {
	licensed := func(ctx context.Context) (bool, error) {
		return entitlement.DeploymentHasFeature(ctx, entitlementChecker, entitlement.FeatureOSVProactiveSync)
	}

	reg.AddQueues(osvingest.Queues)
	jobqueue.Register(reg, &osvingest.BootstrapWorker{Store: store})
	jobqueue.Register(reg, &osvingest.DeltaSyncWorker{Store: store})
	jobqueue.Register(reg, &osvingest.DeltaSyncCoordinatorWorker{Store: store, Licensed: licensed, Enqueuer: reg.Enqueuer()})
	reg.AddPeriodic(deltaSyncCoordinatorInterval, func() river.JobArgs { return osvingest.DeltaSyncCoordinatorArgs{} })

	reg.BeforeStart(func(ctx context.Context) error {
		ok, err := licensed(ctx)
		if err != nil {
			return fmt.Errorf("osv ingest licence check: %w", err)
		}
		if err := osvingest.Reconcile(ctx, store, reg.Enqueuer(), auditLogger, ecosystems, ok); err != nil {
			return fmt.Errorf("reconcile osv proactive sync: %w", err)
		}
		return nil
	})
}
