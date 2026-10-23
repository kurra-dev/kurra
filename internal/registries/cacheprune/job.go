// Package cacheprune is the periodic job that evicts cached files of mirror
// registries nobody has fetched for a while, so a mirror's cache does not grow
// without bound.
//
// A mirror's cache is read-through: an evicted file is fetched from the
// upstream again the next time a client asks for it, so eviction can never
// serve a wrong or missing file, only cost one upstream request. A hosted
// registry's files are its content and are never touched.
package cacheprune

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/catalog"
	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/storage"
)

// DefaultBatchSize is how many files one page of the idle listing holds.
const DefaultBatchSize = 500

// DefaultMaxPerRule bounds how many files one run evicts for one rule, so a
// large backlog is worked off over several runs rather than one long one.
const DefaultMaxPerRule = 20000

// Rule says how long a kind of cached file may go unused.
type Rule struct {
	Ecosystem ecosystem.Ecosystem
	// PathContains and PathExcludes narrow the rule to files whose
	// repository path does (not) contain the text.
	PathContains, PathExcludes string
	// IdleAfter is how long a file may go without being fetched. A rule with
	// no idle period is skipped.
	IdleAfter time.Duration
	// Name labels the rule in logs and metrics.
	Name string
}

// ContentResolver finds the blob store holding a tenant's cache.
type ContentResolver func(ctx context.Context, tenantID string) (storage.Store, error)

// Result is what one run did.
type Result struct {
	// Evicted is how many files were deleted, Failed how many could not be.
	Evicted, Failed int
}

// Job is one configured eviction run.
type Job struct {
	Source  catalog.Pruner
	Content ContentResolver
	Rules   []Rule
	// TenantID, when set, limits the job to one tenant.
	TenantID string
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// BatchSize and MaxPerRule override the defaults when > 0.
	BatchSize, MaxPerRule int

	evicted  metric.Int64Counter
	failures metric.Int64Counter
}

// WithMetrics creates the job's instruments on mp and returns j. Metrics carry
// no tenant or registry labels.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	meter := mp.Meter("kurra/registries/cacheprune")
	j.evicted, _ = meter.Int64Counter("registries.cacheprune.evicted",
		metric.WithDescription("Cached mirror files evicted for going unused, by rule"))
	j.failures, _ = meter.Int64Counter("registries.cacheprune.failures",
		metric.WithDescription("Cached mirror files the job could not evict, by rule"))
	return j
}

func (j *Job) instruments() {
	if j.evicted == nil {
		j.WithMetrics(metricnoop.NewMeterProvider())
	}
}

// Run evicts the files each rule selects. It is idempotent, so concurrent runs
// on several instances are safe, and a file that cannot be deleted does not
// stop the others: it is counted, logged and retried by the next run. The error
// is non-nil only when the listing fails or ctx ends.
func (j *Job) Run(ctx context.Context) (Result, error) {
	j.instruments()
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	started := now()
	batch := j.BatchSize
	if batch <= 0 {
		batch = DefaultBatchSize
	}
	maxPerRule := j.MaxPerRule
	if maxPerRule <= 0 {
		maxPerRule = DefaultMaxPerRule
	}

	var res Result
	for _, rule := range j.Rules {
		if rule.IdleAfter <= 0 {
			continue
		}
		idleBefore := started.Add(-rule.IdleAfter)
		label := metric.WithAttributes(attribute.String("rule", rule.Name))
		after, done := "", 0
		for done < maxPerRule {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			page, err := j.Source.ListIdle(ctx, catalog.IdleFilter{
				TenantID: j.TenantID, Ecosystem: string(rule.Ecosystem), IdleBefore: idleBefore,
				PathContains: rule.PathContains, PathExcludes: rule.PathExcludes,
				AfterKey: after, Limit: batch,
			})
			if err != nil {
				slog.ErrorContext(ctx, "mirror cache prune: list idle files failed", "rule", rule.Name, "err", err)
				return res, err
			}
			for _, e := range page {
				after = e.StorageKey
				done++
				if err := j.evict(ctx, e, idleBefore); err != nil {
					res.Failed++
					j.failures.Add(ctx, 1, label)
					slog.WarnContext(ctx, "mirror cache prune: could not evict a file, will retry",
						"rule", rule.Name, "tenant_id", e.TenantID, "key", e.StorageKey, "err", err)
					continue
				}
				res.Evicted++
				j.evicted.Add(ctx, 1, label)
			}
			if len(page) < batch {
				break
			}
		}
	}
	if res.Evicted > 0 || res.Failed > 0 {
		slog.InfoContext(ctx, "mirror cache prune: run finished", "evicted", res.Evicted, "failed", res.Failed)
	}
	return res, nil
}

// evict deletes the stored object, then forgets its catalog row. In that
// order: a failure in between leaves a row for a missing object, which the
// next run lists again and finishes, where the other order would leave an
// object nothing lists.
func (j *Job) evict(ctx context.Context, e catalog.IdleEntry, idleBefore time.Time) error {
	store, err := j.Content(ctx, e.TenantID)
	if err != nil {
		return err
	}
	if err := store.Delete(ctx, e.StorageKey); err != nil {
		return err
	}
	return j.Source.ForgetIdle(ctx, e.StorageKey, idleBefore)
}
