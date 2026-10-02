// Package reaper is the periodic job that removes the pending Go module
// version rows crashed uploads left behind, together with the zip such an
// upload may have written.
//
// An upload inserts its version as pending, writes the zip and then makes the
// row ready. A pending row older than the grace period is not an upload in
// flight any more; deleting it frees the version for a retry. Content is
// addressed by digest and so shared between versions with identical bytes: the
// store deletes only the objects no other version row references. The job is
// housekeeping, so it checks no entitlement.
package reaper

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"golang.org/x/mod/module"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/gomodpackage"
	"github.com/kurra-dev/kurra/internal/registries"
)

const (
	// DefaultGrace is how old a pending claim must be to be reaped. An upload
	// is bounded by the request body limit, so a claim this old belongs to an
	// upload that died.
	DefaultGrace = 15 * time.Minute
	// DefaultBatchSize bounds how many claims one run reaps.
	DefaultBatchSize = 100
	// Actor is the audit actor of reaps.
	Actor = "system:go-pending-reaper"
)

// Store is the part of gomodpackage.Store the job uses.
type Store interface {
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]gomodpackage.PendingClaim, error)
	ReapPending(ctx context.Context, claim gomodpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error)
}

// Auditor records audit events; audit.Logger is the implementation.
type Auditor interface {
	Record(ctx context.Context, e audit.Event) error
}

// Result is what one run did.
type Result struct {
	// Stale is how many stale claims the run found, Reaped how many it
	// removed, Skipped how many were no longer stale or pending by the time it
	// got to them and Failed how many it could not remove (the next run tries
	// again).
	Stale, Reaped, Skipped, Failed int
}

// Job is one configured reaper run.
type Job struct {
	Store   Store
	Content registries.ContentResolver
	Auditor Auditor
	// Grace is how old a claim must be; DefaultGrace when <= 0.
	Grace time.Duration
	// BatchSize bounds the claims per run; DefaultBatchSize when <= 0.
	BatchSize int
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	reaped metric.Int64Counter
}

// WithMetrics creates the job's instruments on mp and returns j. Metrics carry
// no tenant or registry labels.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	j.reaped, _ = mp.Meter("kurra/gomodpackage/reaper").Int64Counter("go.pending.reaped",
		metric.WithDescription("Pending Go module version claims the reaper handled, by result (ok, skipped, error)"))
	return j
}

// Run reaps the stale claims. It is idempotent, so concurrent runs on several
// instances are safe, and a claim that fails does not stop the others. The
// error is non-nil only when the work list cannot be read or ctx ends.
func (j *Job) Run(ctx context.Context) (Result, error) {
	if j.reaped == nil {
		j.WithMetrics(metricnoop.NewMeterProvider())
	}
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	grace := j.Grace
	if grace <= 0 {
		grace = DefaultGrace
	}
	limit := j.BatchSize
	if limit <= 0 {
		limit = DefaultBatchSize
	}
	cutoff := now().Add(-grace)

	var res Result
	claims, err := j.Store.ListStalePending(ctx, cutoff, limit)
	if err != nil {
		slog.ErrorContext(ctx, "go pending reaper: list stale claims failed", "err", err)
		return res, err
	}
	res.Stale = len(claims)
	for _, claim := range claims {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		reaped, err := j.reap(ctx, claim, cutoff)
		switch {
		case err != nil:
			res.Failed++
			j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "error")))
			slog.WarnContext(ctx, "go pending reaper: reap failed, will retry",
				"version_id", claim.ID, "tenant_id", claim.TenantID, "registry_id", claim.RegistryID, "err", err)
		case !reaped:
			res.Skipped++
			j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "skipped")))
		default:
			res.Reaped++
			j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "ok")))
			j.audit(ctx, claim)
		}
	}
	if res.Stale > 0 {
		slog.InfoContext(ctx, "go pending reaper: run finished",
			"stale", res.Stale, "reaped", res.Reaped, "skipped", res.Skipped, "failed", res.Failed)
	}
	return res, nil
}

func (j *Job) reap(ctx context.Context, claim gomodpackage.PendingClaim, cutoff time.Time) (bool, error) {
	deleteBlobs := func(ctx context.Context, keys []string) error {
		blobs, err := j.Content(ctx, claim.TenantID)
		if err != nil {
			return err
		}
		for _, key := range keys {
			if err := blobs.Delete(ctx, key); err != nil {
				return err
			}
		}
		return nil
	}
	return j.Store.ReapPending(ctx, claim, cutoff, deleteBlobs)
}

func (j *Job) audit(ctx context.Context, claim gomodpackage.PendingClaim) {
	if j.Auditor == nil {
		return
	}
	path, err := module.UnescapePath(claim.EscapedModule)
	if err != nil {
		path = claim.EscapedModule
	}
	err = j.Auditor.Record(ctx, audit.Event{
		Actor:    Actor,
		Action:   audit.ActionHostedPendingReaped,
		TenantID: claim.TenantID,
		Detail: "registry_id=" + claim.RegistryID + " ecosystem=go module=" + strconv.Quote(path) +
			" version=" + strconv.Quote(claim.Version) +
			" pending_since=" + claim.Since.UTC().Format(time.RFC3339),
	})
	if err != nil {
		slog.WarnContext(ctx, "go pending reaper: audit record failed", "version_id", claim.ID, "err", err)
	}
}
