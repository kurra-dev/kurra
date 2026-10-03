// Package reaper is the periodic job that removes the pending Terraform module
// and provider version rows crashed uploads left behind, together with the
// objects such an upload may have written.
//
// An upload inserts its version as pending, writes its objects and then makes
// the row ready. A pending row older than the grace period is not an upload in
// flight any more; deleting it frees the version for a retry. Objects are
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

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

const (
	// DefaultGrace is how old a pending claim must be to be reaped. An upload
	// is bounded by the request body limit, so a claim this old belongs to an
	// upload that died.
	DefaultGrace = 15 * time.Minute
	// DefaultBatchSize bounds how many claims one run reaps per source.
	DefaultBatchSize = 100
	// Actor is the audit actor of reaps.
	Actor = "system:terraform-pending-reaper"
)

// Store is the part of terraformpackage.Store and terraformpackage.ProviderStore
// the job uses.
type Store interface {
	ListStalePending(ctx context.Context, cutoff time.Time, limit int) ([]terraformpackage.PendingClaim, error)
	ReapPending(ctx context.Context, claim terraformpackage.PendingClaim, cutoff time.Time, deleteBlobs func(ctx context.Context, keys []string) error) (bool, error)
}

// Source is one kind of version row the job reaps.
type Source struct {
	// Kind is "module" or "provider", for the audit line.
	Kind  string
	Store Store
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
	Sources []Source
	Content registries.ContentResolver
	Auditor Auditor
	// Grace is how old a claim must be; DefaultGrace when <= 0.
	Grace time.Duration
	// BatchSize bounds the claims per source and run; DefaultBatchSize when <= 0.
	BatchSize int
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	reaped metric.Int64Counter
}

// WithMetrics creates the job's instruments on mp and returns j. Metrics carry
// no tenant or registry labels.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	j.reaped, _ = mp.Meter("kurra/terraformpackage/reaper").Int64Counter("terraform.pending.reaped",
		metric.WithDescription("Pending Terraform version claims the reaper handled, by result (ok, skipped, error)"))
	return j
}

// Run reaps the stale claims. It is idempotent, so concurrent runs on several
// instances are safe, and a claim that fails does not stop the others. The
// error is non-nil only when a work list cannot be read or ctx ends.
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
	var listErr error
	for _, src := range j.Sources {
		claims, err := src.Store.ListStalePending(ctx, cutoff, limit)
		if err != nil {
			slog.ErrorContext(ctx, "terraform pending reaper: list stale claims failed", "kind", src.Kind, "err", err)
			listErr = err
			continue
		}
		res.Stale += len(claims)
		for _, claim := range claims {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			reaped, err := j.reap(ctx, src.Store, claim, cutoff)
			switch {
			case err != nil:
				res.Failed++
				j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "error")))
				slog.WarnContext(ctx, "terraform pending reaper: reap failed, will retry",
					"kind", src.Kind, "version_id", claim.ID, "tenant_id", claim.TenantID, "registry_id", claim.RegistryID, "err", err)
			case !reaped:
				res.Skipped++
				j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "skipped")))
			default:
				res.Reaped++
				j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "ok")))
				j.audit(ctx, src.Kind, claim)
			}
		}
	}
	if res.Stale > 0 {
		slog.InfoContext(ctx, "terraform pending reaper: run finished",
			"stale", res.Stale, "reaped", res.Reaped, "skipped", res.Skipped, "failed", res.Failed)
	}
	return res, listErr
}

func (j *Job) reap(ctx context.Context, store Store, claim terraformpackage.PendingClaim, cutoff time.Time) (bool, error) {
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
	return store.ReapPending(ctx, claim, cutoff, deleteBlobs)
}

func (j *Job) audit(ctx context.Context, kind string, claim terraformpackage.PendingClaim) {
	if j.Auditor == nil {
		return
	}
	err := j.Auditor.Record(ctx, audit.Event{
		Actor:    Actor,
		Action:   audit.ActionHostedPendingReaped,
		TenantID: claim.TenantID,
		Detail: "registry_id=" + claim.RegistryID + " ecosystem=terraform kind=" + kind + " name=" + strconv.Quote(claim.Name) +
			" version=" + strconv.Quote(claim.Version) +
			" pending_since=" + claim.Since.UTC().Format(time.RFC3339),
	})
	if err != nil {
		slog.WarnContext(ctx, "terraform pending reaper: audit record failed", "version_id", claim.ID, "err", err)
	}
}
