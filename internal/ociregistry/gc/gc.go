// Package gc is the periodic job that looks after every hosted Docker and Helm
// registry: it removes expired upload sessions, purges removed images once
// their retention period has ended, removes untagged images where a registry's
// policy asks for it, deletes blob links and blobs nothing refers to once
// their grace period has passed, and deletes the objects of everything that
// was deleted. It is housekeeping, so it checks no entitlement: a lapsed
// license does not stop it.
package gc

import (
	"context"
	"log/slog"
	"maps"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/ociregistry"
	"github.com/kurra-dev/kurra/internal/registries"
)

const pageSize = 100

// Lister lists the hosted registries to look after, Docker and Helm ones, in
// id order.
type Lister interface {
	HostedRegistries(ctx context.Context, afterID string, limit int) ([]registries.Registry, error)
}

// Auditor records audit events; audit.Logger is the implementation.
type Auditor interface {
	Record(ctx context.Context, e audit.Event) error
}

// Result is what one run did, summed over the registries.
type Result struct {
	// Registries is how many registries the run looked at and Failed how
	// many of them had a step fail (the next run tries again).
	Registries, Failed int
	ociregistry.GCResult
}

// Job is one configured run.
type Job struct {
	Registries Lister
	Meta       ociregistry.MetaStore
	Content    registries.ContentResolver
	Auditor    Auditor
	// BatchSize bounds the items of each step per registry and run; the
	// engine's default when <= 0.
	BatchSize int
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// OnPurged, when set, hears of the manifests a run purged in a registry,
	// for registries that keep records of their own about them.
	OnPurged func(ctx context.Context, reg registries.Registry, purged []ociregistry.RepoManifest)

	handled metric.Int64Counter
}

// WithMetrics creates the job's instruments on mp and returns j. Metrics carry
// no tenant or registry labels.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	j.handled, _ = mp.Meter("kurra/ociregistry/gc").Int64Counter("oci.gc.items",
		metric.WithDescription("Items Docker registry garbage collection handled, by kind (cleaned, purged, links, blobs, objects, uploads)"))
	return j
}

func (j *Job) count(ctx context.Context, kind string, n int) {
	if n > 0 {
		j.handled.Add(ctx, int64(n), metric.WithAttributes(attribute.String("kind", kind)))
	}
}

// Run collects the garbage of every hosted Docker registry. It is idempotent,
// so concurrent runs on several instances are safe, and a registry that fails
// does not stop the others. The error is non-nil only when the registry list
// cannot be read or ctx ends.
func (j *Job) Run(ctx context.Context) (Result, error) {
	if j.handled == nil {
		j.WithMetrics(metricnoop.NewMeterProvider())
	}
	var res Result
	after := ""
	for {
		page, err := j.Registries.HostedRegistries(ctx, after, pageSize)
		if err != nil {
			return res, err
		}
		for _, reg := range page {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			j.collect(ctx, reg, &res)
		}
		if len(page) < pageSize {
			return res, nil
		}
		after = page[len(page)-1].ID
	}
}

func (j *Job) collect(ctx context.Context, reg registries.Registry, res *Result) {
	res.Registries++
	store, err := j.Content(ctx, reg.TenantID)
	if err != nil {
		// A tenant without a bucket has no objects to look after.
		slog.DebugContext(ctx, "oci gc: no storage for registry", "tenant_id", reg.TenantID, "registry_id", reg.ID, "err", err)
		return
	}
	cfg := ociregistry.Config{
		TenantID: reg.TenantID, RegistryID: reg.ID, Meta: j.Meta, Blobs: ociregistry.NewBlobStore(store),
		GCGrace: time.Duration(registries.DockerGCGraceHours(reg.Settings)) * time.Hour,
	}
	if j.Now != nil {
		cfg.Now = func() time.Time { return j.Now().UTC() }
	}
	eng, err := ociregistry.New(cfg)
	if err != nil {
		res.Failed++
		slog.WarnContext(ctx, "oci gc: build engine failed", "registry_id", reg.ID, "err", err)
		return
	}
	out, err := eng.CollectGarbage(ctx, ociregistry.GCOptions{
		RetentionDays: reg.RetentionDays,
		UntaggedDays:  registries.DockerUntaggedRetentionDays(reg.Settings),
		Batch:         j.BatchSize,
	})
	if err != nil {
		res.Failed++
		slog.WarnContext(ctx, "oci gc: run failed, will retry", "tenant_id", reg.TenantID, "registry_id", reg.ID, "err", err)
	}
	res.Cleaned = append(res.Cleaned, out.Cleaned...)
	res.Purged = append(res.Purged, out.Purged...)
	res.Links += out.Links
	res.Blobs += out.Blobs
	res.Objects += out.Objects
	res.Uploads += out.Uploads
	j.count(ctx, "cleaned", len(out.Cleaned))
	j.count(ctx, "purged", len(out.Purged))
	j.count(ctx, "links", out.Links)
	j.count(ctx, "blobs", out.Blobs)
	j.count(ctx, "objects", out.Objects)
	j.count(ctx, "uploads", out.Uploads)
	for _, m := range out.Cleaned {
		j.audit(ctx, reg, audit.ActionHostedCleanup, m, map[string]any{"reason": "untagged"})
	}
	for _, m := range out.Purged {
		j.audit(ctx, reg, audit.ActionHostedPurge, m, map[string]any{"via": "retention"})
	}
	if j.OnPurged != nil && len(out.Purged) > 0 {
		j.OnPurged(ctx, reg, out.Purged)
	}
}

// audit records action on m, with extra merged into the metadata.
func (j *Job) audit(ctx context.Context, reg registries.Registry, action string, m ociregistry.RepoManifest, extra map[string]any) {
	if j.Auditor == nil {
		return
	}
	meta := map[string]any{
		"registry_id": reg.ID,
		"ecosystem":   string(reg.Ecosystem),
		"name":        m.Repo,
		"version":     m.Digest,
	}
	maps.Copy(meta, extra)
	err := j.Auditor.Record(ctx, audit.Event{
		Actor:    ociregistry.GCActor,
		Action:   action,
		TenantID: reg.TenantID,
		Metadata: meta,
	})
	if err != nil {
		slog.WarnContext(ctx, "oci gc: audit record failed", "registry_id", reg.ID, "err", err)
	}
}
