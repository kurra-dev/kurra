package tenantpurge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/tenancy"
)

// DefaultBatchSize bounds how many marked tenants one pass looks at.
const DefaultBatchSize = 20

// Actor is the audit actor of the purges the job finishes.
const Actor = "system:tenant-purge"

// Source lists the tenants whose purge is begun and not finished;
// tenancy.OrgTenantStore is the implementation.
type Source interface {
	ListPurgingTenants(ctx context.Context, limit int) ([]tenancy.Tenant, error)
}

// Completer finishes the purge of one tenant; Purger is the implementation.
type Completer interface {
	Complete(ctx context.Context, t tenancy.Tenant) (int, error)
}

// Auditor records audit events; audit.Logger is the implementation.
type Auditor interface {
	Record(ctx context.Context, e audit.Event) error
}

// Result is what one run did.
type Result struct {
	// Purged is how many tenants the run finished, Objects how many stored
	// objects it deleted for them.
	Purged, Objects int
	// Failed is how many it could not finish; the next run tries again.
	Failed int
}

// Job finishes the purge of every tenant marked by Begin.
type Job struct {
	Source    Source
	Purger    Completer
	Auditor   Auditor
	BatchSize int
}

// Run finishes the marked tenants, passing over the list again until a pass
// finishes none, so a tenant marked while it runs is picked up. It is
// idempotent, so concurrent runs on several instances are safe, and a tenant
// that fails does not stop the others: it is logged and retried by the next
// run. The error is non-nil when the list cannot be read, ctx ends, or a
// tenant could not be finished.
func (j *Job) Run(ctx context.Context) (Result, error) {
	limit := j.BatchSize
	if limit <= 0 {
		limit = DefaultBatchSize
	}
	var res Result
	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		marked, err := j.Source.ListPurgingTenants(ctx, limit)
		if err != nil {
			slog.ErrorContext(ctx, "tenant purge: list marked tenants failed", "err", err)
			return res, err
		}
		purged := 0
		failed := 0
		for _, t := range marked {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			objects, err := j.Purger.Complete(ctx, t)
			res.Objects += objects
			switch {
			case errors.Is(err, tenancy.ErrNotFound):
				// Finished by someone else in the meantime.
			case err != nil:
				failed++
				slog.ErrorContext(ctx, "tenant purge: finishing a purge failed; it will be retried",
					"tenant_id", t.ID, "deleted_objects", objects, "err", err)
			default:
				purged++
				j.record(ctx, t, objects)
			}
		}
		res.Purged += purged
		res.Failed = failed
		if purged == 0 {
			if failed > 0 {
				return res, fmt.Errorf("tenant purge: %d tenants could not be finished", failed)
			}
			return res, nil
		}
	}
}

func (j *Job) record(ctx context.Context, t tenancy.Tenant, objects int) {
	if j.Auditor == nil {
		return
	}
	err := j.Auditor.Record(ctx, audit.Event{
		Actor:          Actor,
		Action:         audit.ActionTenantPurgeComplete,
		TenantID:       t.ID,
		OrganizationID: t.OrganizationID,
		Metadata: map[string]any{
			"tenant_id":       t.ID,
			"tenant_slug":     t.Slug,
			"deleted_objects": objects,
		},
	})
	if err != nil {
		slog.WarnContext(ctx, "audit record failed", "err", err)
	}
}
