// Package pendingreaper is the periodic job that removes the pending version
// claims crashed publishes left behind, together with the content such a
// publish may have written, for every ecosystem that publishes through a
// claim-then-complete protocol.
//
// A publish inserts its version as pending, writes its content and then makes
// the row ready. A pending row older than the grace period is not a publish
// in flight any more; deleting it frees the version for a retry. Content is
// addressed by digest and so shared between versions with identical bytes:
// the store deletes only the objects no other version row references. The
// job is housekeeping, so it checks no entitlement.
//
// The job knows nothing about an ecosystem's store. A Source turns the
// store's stale claims into Claims, each carrying the ecosystem's own audit
// text and a Reap closure over the store call.
package pendingreaper

import (
	"context"
	"log/slog"
	"maps"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

const (
	// DefaultGrace is how old a pending claim must be to be reaped. A
	// publish is bounded by the request body limit, so a claim this old
	// belongs to a publish that died.
	DefaultGrace = 15 * time.Minute
	// DefaultBatchSize bounds how many claims one run reaps per source.
	DefaultBatchSize = 100

	defaultIDLogKey = "version_id"
)

// Claim is one stale pending claim, as a source lists it.
type Claim struct {
	ID, TenantID, RegistryID string
	// Since is when the claim was made.
	Since time.Time
	// Metadata names the claimed artifact in its audit event, for example
	// {"name": "demo", "version": "1.0.0"}. The job adds registry_id,
	// ecosystem and pending_since itself.
	Metadata map[string]any
	// Reap removes the claim and the keys it owns, deleting objects through
	// deleteKeys. It reports false when the claim was no longer stale or
	// pending by the time it ran.
	Reap func(ctx context.Context, cutoff time.Time, deleteKeys func(ctx context.Context, keys []string) error) (bool, error)
}

// Source lists the stale claims of one kind of version row.
type Source struct {
	// Kind distinguishes several sources of one ecosystem (Terraform's
	// "module" and "provider"). When set, the job adds it to its list-failed
	// and reap-failed log lines. Empty otherwise.
	Kind string
	// List returns up to limit claims older than cutoff.
	List func(ctx context.Context, cutoff time.Time, limit int) ([]Claim, error)
}

// Spec names the ecosystem and its telemetry.
type Spec struct {
	// Ecosystem is the lower-case name used in log messages and in the audit
	// actor ("system:<ecosystem>-pending-reaper") and metadata.
	Ecosystem string
	// Meter, MetricName and MetricDescription define the counter of reaped
	// claims, by result.
	Meter, MetricName, MetricDescription string
	// IDLogKey is the log attribute that carries a claim's id; "version_id"
	// when empty.
	IDLogKey string
}

// Auditor records audit events; audit.Logger is the implementation.
type Auditor interface {
	Record(ctx context.Context, e audit.Event) error
}

// Result is what one run did.
type Result struct {
	// Stale is how many stale claims the run found, Reaped how many it
	// removed, Skipped how many were no longer stale or pending by the time
	// it got to them and Failed how many it could not remove (the next run
	// tries again).
	Stale, Reaped, Skipped, Failed int
}

// Job is one configured reaper run.
type Job struct {
	Spec    Spec
	Sources []Source
	Content registries.ContentResolver
	// Auditor may be nil, which skips the audit record.
	Auditor Auditor
	// Grace is how old a claim must be; DefaultGrace when <= 0.
	Grace time.Duration
	// BatchSize bounds the claims per source and run; DefaultBatchSize when <= 0.
	BatchSize int
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	reaped metric.Int64Counter
}

// WithMetrics creates the job's instrument on mp and returns j. Metrics
// carry no tenant or registry labels.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	j.reaped, _ = mp.Meter(j.Spec.Meter).Int64Counter(j.Spec.MetricName,
		metric.WithDescription(j.Spec.MetricDescription))
	return j
}

// Run reaps the stale claims. It is idempotent, so concurrent runs on several
// instances are safe, and a claim that fails does not stop the others. The
// error is non-nil only when a work list cannot be read or ctx ends. A source
// whose list fails is skipped; the others still run and the last list error
// is returned.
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
	idKey := j.Spec.IDLogKey
	if idKey == "" {
		idKey = defaultIDLogKey
	}
	prefix := j.Spec.Ecosystem + " pending reaper: "
	cutoff := now().Add(-grace)

	var res Result
	var listErr error
	for _, src := range j.Sources {
		claims, err := src.List(ctx, cutoff, limit)
		if err != nil {
			slog.ErrorContext(ctx, prefix+"list stale claims failed", withKind(src.Kind, "err", err)...)
			listErr = err
			continue
		}
		res.Stale += len(claims)
		for _, claim := range claims {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			reaped, err := j.reap(ctx, claim, cutoff)
			switch {
			case err != nil:
				res.Failed++
				j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "error")))
				slog.WarnContext(ctx, prefix+"reap failed, will retry",
					withKind(src.Kind, idKey, claim.ID, "tenant_id", claim.TenantID, "registry_id", claim.RegistryID, "err", err)...)
			case !reaped:
				res.Skipped++
				j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "skipped")))
			default:
				res.Reaped++
				j.reaped.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "ok")))
				j.audit(ctx, idKey, prefix, claim)
			}
		}
	}
	if res.Stale > 0 {
		slog.InfoContext(ctx, prefix+"run finished",
			"stale", res.Stale, "reaped", res.Reaped, "skipped", res.Skipped, "failed", res.Failed)
	}
	return res, listErr
}

func (j *Job) reap(ctx context.Context, claim Claim, cutoff time.Time) (bool, error) {
	deleteKeys := func(ctx context.Context, keys []string) error {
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
	return claim.Reap(ctx, cutoff, deleteKeys)
}

func (j *Job) audit(ctx context.Context, idKey, prefix string, claim Claim) {
	if j.Auditor == nil {
		return
	}
	meta := maps.Clone(claim.Metadata)
	if meta == nil {
		meta = map[string]any{}
	}
	meta["registry_id"] = claim.RegistryID
	meta["ecosystem"] = j.Spec.Ecosystem
	meta["pending_since"] = claim.Since.UTC().Format(time.RFC3339)
	err := j.Auditor.Record(ctx, audit.Event{
		Actor:    "system:" + j.Spec.Ecosystem + "-pending-reaper",
		Action:   audit.ActionHostedPendingReaped,
		TenantID: claim.TenantID,
		Metadata: meta,
	})
	if err != nil {
		slog.WarnContext(ctx, prefix+"audit record failed", idKey, claim.ID, "err", err)
	}
}

// withKind puts a "kind" attribute first when kind is set.
func withKind(kind string, args ...any) []any {
	if kind == "" {
		return args
	}
	return append([]any{"kind", kind}, args...)
}
