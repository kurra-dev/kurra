package main

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/jobqueue"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/tenancy"
	"github.com/kurra-dev/kurra/internal/tenantpurge"
)

// tenantPurgeInterval is how often the job runs on its own. An admin's purge
// request starts it at once; the schedule resumes a purge that failed or was
// interrupted.
const tenantPurgeInterval = 5 * time.Minute

// newTenantPurgeExtension schedules the job that finishes tenant purges
// (internal/tenantpurge) and returns the function that starts it at once. It
// checks no entitlement, so purges finish under a license lapse.
func newTenantPurgeExtension(
	reg *jobqueue.Registry,
	store tenancy.OrgTenantStore,
	lister tenantpurge.RegistryLister,
	content registries.ContentResolver,
	invalidate func(tenantID string),
	auditor tenantpurge.Auditor,
) func(context.Context) error {
	job := &tenantpurge.Job{
		Source: store,
		Purger: tenantpurge.Purger{
			Store:      store,
			Registries: lister,
			Content:    tenantpurge.ContentFrom(content, cache.ErrBucketNotConfigured),
			Invalidate: invalidate,
		},
		Auditor: auditor,
	}
	jobqueue.Register(reg, &tenantpurge.Worker{Job: job})
	reg.AddPeriodic(tenantPurgeInterval, func() river.JobArgs { return tenantpurge.Args{} })

	enqueuer := reg.Enqueuer()
	return func(ctx context.Context) error {
		_, err := enqueuer.Insert(ctx, tenantpurge.Args{}, nil)
		return err
	}
}
