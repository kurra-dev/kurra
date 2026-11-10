// Package reaper is the periodic job that deletes the .deb files of hosted apt
// registries that no package references.
//
// An upload writes the .deb under its digest and then lists the package, so an
// upload that is refused (a duplicate, an older version) or dies in between
// leaves a file no package row points at, and a purge whose delete failed
// leaves the file of a purged package. The job lists each registry's pool and
// deletes the files older than the grace period that no package that is not
// purged references. Files are addressed by digest, so the store decides which
// of them are still referenced while it holds the registry's content lock, and
// an upload that lists its package afterwards finds its file missing and
// writes it again. The job is housekeeping, so it checks no entitlement.
package reaper

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/aptpackage"
	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

const (
	// DefaultGrace is how old a file must be to be deleted. An upload is
	// bounded by the request body limit, so a file this old whose package is
	// not listed belongs to an upload that ended.
	DefaultGrace = time.Hour
	// Actor is the audit actor of cleanups.
	Actor = "system:apt-pool-reaper"

	registryBatch = 100
	listBatch     = 1000
)

// Store is the part of aptpackage.Store the job uses.
type Store interface {
	ListPoolRegistries(ctx context.Context, after string, limit int) ([]aptpackage.PoolRegistry, error)
	ReapPool(ctx context.Context, tenantID, registryID string, digests []string, deleteBlobs func(ctx context.Context, keys []string) error) (int, error)
}

// Auditor records audit events; audit.Logger is the implementation.
type Auditor interface {
	Record(ctx context.Context, e audit.Event) error
}

// Result is what one run did.
type Result struct {
	// Registries is how many registries the run looked at, Deleted how many
	// files it deleted and Failed how many registries it could not finish
	// (the next run tries again).
	Registries, Deleted, Failed int
}

// Job is one configured reaper run.
type Job struct {
	Store   Store
	Content registries.ContentResolver
	Auditor Auditor
	// Grace is how old a file must be; DefaultGrace when <= 0.
	Grace time.Duration
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	reaped metric.Int64Counter
}

// WithMetrics creates the job's instruments on mp and returns j. Metrics carry
// no tenant or registry labels.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	j.reaped, _ = mp.Meter("kurra/aptpackage/reaper").Int64Counter("apt.pool.reaped",
		metric.WithDescription("Unreferenced apt pool files the reaper handled, by result (ok, error)"))
	return j
}

// Run reaps every hosted apt registry's unreferenced old files. It is
// idempotent, so concurrent runs on several instances are safe, and a registry
// that fails does not stop the others. The error is non-nil only when the
// registry list cannot be read or ctx ends.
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
	cutoff := now().Add(-grace)

	var res Result
	after := ""
	for {
		regs, err := j.Store.ListPoolRegistries(ctx, after, registryBatch)
		if err != nil {
			slog.ErrorContext(ctx, "apt pool reaper: list registries failed", "err", err)
			return res, err
		}
		for _, reg := range regs {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			res.Registries++
			n, err := j.reapRegistry(ctx, reg, cutoff)
			res.Deleted += n
			if err != nil {
				res.Failed++
				j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "error")))
				slog.WarnContext(ctx, "apt pool reaper: registry failed, will retry",
					"tenant_id", reg.TenantID, "registry_id", reg.RegistryID, "err", err)
			}
			if n > 0 {
				j.reaped.Add(ctx, int64(n), metric.WithAttributes(attribute.String("result", "ok")))
				j.audit(ctx, reg, n)
			}
		}
		if len(regs) < registryBatch {
			break
		}
		after = regs[len(regs)-1].RegistryID
	}
	if res.Deleted > 0 || res.Failed > 0 {
		slog.InfoContext(ctx, "apt pool reaper: run finished",
			"registries", res.Registries, "deleted", res.Deleted, "failed", res.Failed)
	}
	return res, nil
}

// reapRegistry deletes the registry's unreferenced files older than cutoff and
// returns how many it deleted.
func (j *Job) reapRegistry(ctx context.Context, reg aptpackage.PoolRegistry, cutoff time.Time) (int, error) {
	blobs, err := j.Content(ctx, reg.TenantID)
	if err != nil {
		return 0, err
	}
	lister, ok := blobs.(storage.PrefixStore)
	if !ok {
		return 0, nil
	}
	deleteBlobs := func(ctx context.Context, keys []string) error {
		for _, key := range keys {
			if err := blobs.Delete(ctx, key); err != nil {
				return err
			}
		}
		return nil
	}
	deleted := 0
	cursor := ""
	for {
		page, err := lister.ListPrefix(ctx, aptpackage.PoolPrefix(reg.RegistryID), cursor, listBatch)
		if err != nil {
			return deleted, err
		}
		var digests []string
		for _, o := range page.Objects {
			digest := aptpackage.PoolDigest(reg.RegistryID, o.Key)
			// A file with no known modification time is left alone.
			if digest == "" || o.LastModified.IsZero() || !o.LastModified.Before(cutoff) {
				continue
			}
			digests = append(digests, digest)
		}
		n, err := j.Store.ReapPool(ctx, reg.TenantID, reg.RegistryID, digests, deleteBlobs)
		deleted += n
		if err != nil {
			return deleted, err
		}
		if page.NextCursor == "" {
			return deleted, nil
		}
		cursor = page.NextCursor
	}
}

func (j *Job) audit(ctx context.Context, reg aptpackage.PoolRegistry, n int) {
	if j.Auditor == nil {
		return
	}
	err := j.Auditor.Record(ctx, audit.Event{
		Actor:    Actor,
		Action:   audit.ActionHostedCleanup,
		TenantID: reg.TenantID,
		Metadata: map[string]any{
			"registry_id": reg.RegistryID,
			"ecosystem":   "apt",
			"reason":      "unreferenced_package_file",
			"files":       n,
		},
	})
	if err != nil {
		slog.WarnContext(ctx, "apt pool reaper: audit record failed", "registry_id", reg.RegistryID, "err", err)
	}
}
