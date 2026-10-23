// Package retention is the periodic job that purges removed registries once
// their retention period has ended, through the same Purger the admin purge
// endpoint uses.
//
// It is housekeeping on content the tenant already removed, so it checks no
// entitlement: a lapsed license does not stop it.
package retention

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

// DefaultBatchSize bounds how many registries one run purges.
const DefaultBatchSize = 20

// Actor is the audit actor of purges the job makes.
const Actor = "system:registry-retention"

// Source lists the registries that are due for a purge.
type Source interface {
	ListPurgeDue(ctx context.Context, now time.Time, limit int) ([]registries.Registry, error)
}

// Purger purges one registry; registries.Purger is the implementation.
type Purger interface {
	Purge(ctx context.Context, r registries.Registry) (registries.Registry, int, error)
}

// Auditor records audit events; audit.Logger is the implementation.
type Auditor interface {
	Record(ctx context.Context, e audit.Event) error
}

// Result is what one run did.
type Result struct {
	// Due is how many registries the run picked up.
	Due int
	// Purged is how many it purged, Resumed of which were purged earlier
	// without their content delete finishing.
	Purged, Resumed int
	// Failed is how many it could not purge; the next run tries again.
	Failed int
	// Skipped is how many were no longer due (restored or purged by
	// someone else in the meantime).
	Skipped int
	// Objects is how many stored objects the run deleted.
	Objects int
}

// Job is one configured retention run.
type Job struct {
	Source  Source
	Purger  Purger
	Auditor Auditor
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// BatchSize bounds the registries per run; DefaultBatchSize when <= 0.
	BatchSize int

	runs     metric.Int64Counter
	purges   metric.Int64Counter
	objects  metric.Int64Counter
	duration metric.Float64Histogram
}

// WithMetrics creates the job's instruments on mp and returns j. Without
// it the job records no metrics. Metrics carry no tenant or registry labels.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	meter := mp.Meter("kurra/registries/retention")
	j.runs, _ = meter.Int64Counter("registries.retention.runs",
		metric.WithDescription("Retention job runs, by result"))
	j.purges, _ = meter.Int64Counter("registries.retention.purges",
		metric.WithDescription("Registries the retention job purged, by result (ok, error, skipped) and whether it resumed an unfinished purge"))
	j.objects, _ = meter.Int64Counter("registries.retention.objects_deleted",
		metric.WithDescription("Stored objects deleted by retention purges"))
	j.duration, _ = meter.Float64Histogram("registries.retention.duration",
		metric.WithDescription("Duration of a retention job run"), metric.WithUnit("s"))
	return j
}

func (j *Job) instruments() {
	if j.runs != nil {
		return
	}
	j.WithMetrics(metricnoop.NewMeterProvider())
}

// Run purges the registries that are due: removed ones past their
// retention, and purged ones whose content delete never finished (a crash
// after the mark, or a storage error). It is idempotent, so concurrent runs
// on several instances are safe, and a registry that fails does not stop
// the others: it is counted, logged and retried by the next run. The error
// is non-nil only when the work list cannot be read or ctx ends.
func (j *Job) Run(ctx context.Context) (Result, error) {
	j.instruments()
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	started := now()
	limit := j.BatchSize
	if limit <= 0 {
		limit = DefaultBatchSize
	}

	var res Result
	finish := func(outcome string) {
		j.runs.Add(ctx, 1, metric.WithAttributes(attribute.String("result", outcome)))
		j.duration.Record(ctx, now().Sub(started).Seconds())
	}

	due, err := j.Source.ListPurgeDue(ctx, started, limit)
	if err != nil {
		finish("error")
		slog.ErrorContext(ctx, "registry retention: list due registries failed", "err", err)
		return res, err
	}
	res.Due = len(due)

	for _, r := range due {
		if err := ctx.Err(); err != nil {
			finish("error")
			return res, err
		}
		resumed := r.State == registries.StatePurged
		// A removed registry is purged only past its retention; the
		// store's list is a coarse filter and a restore may have won.
		if !resumed && !registries.PastRetention(r, started) {
			res.Skipped++
			j.count(ctx, "skipped", resumed)
			continue
		}
		purged, deleted, err := j.Purger.Purge(ctx, r)
		switch {
		case errors.Is(err, registries.ErrState), errors.Is(err, registries.ErrNotFound):
			res.Skipped++
			j.count(ctx, "skipped", resumed)
			slog.InfoContext(ctx, "registry retention: registry no longer due",
				"registry_id", r.ID, "tenant_id", r.TenantID, "err", err)
		case err != nil:
			res.Failed++
			j.count(ctx, "error", resumed)
			slog.WarnContext(ctx, "registry retention: purge failed, will retry",
				"registry_id", r.ID, "tenant_id", r.TenantID, "ecosystem", r.Ecosystem, "resumed", resumed, "err", err)
		default:
			res.Purged++
			res.Objects += deleted
			if resumed {
				res.Resumed++
			}
			j.count(ctx, "ok", resumed)
			j.objects.Add(ctx, int64(deleted))
			slog.InfoContext(ctx, "registry retention: purged registry",
				"registry_id", purged.ID, "tenant_id", purged.TenantID, "ecosystem", purged.Ecosystem,
				"resumed", resumed, "deleted_objects", deleted)
			j.audit(ctx, purged, deleted, resumed)
		}
	}

	if res.Due > 0 {
		slog.InfoContext(ctx, "registry retention: run finished",
			"due", res.Due, "purged", res.Purged, "resumed", res.Resumed,
			"failed", res.Failed, "skipped", res.Skipped, "deleted_objects", res.Objects)
	}
	finish("ok")
	return res, nil
}

func (j *Job) count(ctx context.Context, result string, resumed bool) {
	j.purges.Add(ctx, 1, metric.WithAttributes(
		attribute.String("result", result), attribute.Bool("resumed", resumed)))
}

func (j *Job) audit(ctx context.Context, r registries.Registry, deleted int, resumed bool) {
	if j.Auditor == nil {
		return
	}
	err := j.Auditor.Record(ctx, audit.Event{
		Actor:    Actor,
		Action:   audit.ActionRegistryRetentionPurge,
		TenantID: r.TenantID,
		Detail: "registry_id=" + r.ID + " slug=" + strconv.Quote(r.Slug) + " ecosystem=" + string(r.Ecosystem) +
			" kind=" + string(r.Kind) + " deleted_objects=" + strconv.Itoa(deleted) +
			" resumed=" + strconv.FormatBool(resumed),
	})
	if err != nil {
		slog.WarnContext(ctx, "registry retention: audit record failed", "registry_id", r.ID, "err", err)
	}
}
