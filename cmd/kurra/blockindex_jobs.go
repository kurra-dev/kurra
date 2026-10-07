package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/blockindex"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

const (
	blockIndexRecheckInterval = time.Hour
	blockIndexPruneInterval   = 24 * time.Hour
)

// newBlockIndexExtension schedules re-evaluation of open blocked-artifact
// entries (when a rechecker exists, i.e. an enterprise build with
// governance) and pruning of long-resolved ones.
func newBlockIndexExtension(reg *jobqueue.Registry, store blockindex.Store, rechecker blockindex.Rechecker, tenants tenancy.Store, logger *slog.Logger) {
	if rechecker != nil {
		jobqueue.Register(reg, &blockindex.RecheckWorker{
			Store:     store,
			Rechecker: rechecker,
			OrgOf: func(ctx context.Context, tenantID string) (string, error) {
				t, err := tenants.GetTenant(ctx, tenantID)
				return t.OrganizationID, err
			},
			Logger: logger,
		})
		reg.AddPeriodic(blockIndexRecheckInterval, func() river.JobArgs { return blockindex.RecheckArgs{} })
	}
	jobqueue.Register(reg, &blockindex.PruneWorker{Store: store})
	reg.AddPeriodic(blockIndexPruneInterval, func() river.JobArgs { return blockindex.PruneArgs{} })
}
