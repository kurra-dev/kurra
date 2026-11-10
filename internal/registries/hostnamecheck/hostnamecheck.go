// Package hostnamecheck is the periodic job that rechecks the custom
// hostnames of registries that were verified when they were claimed. A name
// stays a registry's only while its DNS keeps pointing at the registry: one
// that stops is flagged at once, and released once it has failed for the
// whole grace period. That answers a domain changing hands, or a record
// being taken down, without a flapping resolver costing anyone a hostname.
package hostnamecheck

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/registries"
)

const (
	// DefaultBatchSize bounds how many hostnames one run rechecks.
	DefaultBatchSize = 500
	// DefaultConcurrency bounds the DNS lookups in flight.
	DefaultConcurrency = 8
	// DefaultGrace is how long a hostname may fail before it is released.
	DefaultGrace = 7 * 24 * time.Hour
)

// Actor is the audit actor of what the job does.
const Actor = "system:registry-hostnames"

// Auditor records audit events; audit.Logger is the implementation.
type Auditor interface {
	Record(ctx context.Context, e audit.Event) error
}

// Result is what one run did.
type Result struct {
	Checked, Passed, Failing, Released, Gone int
	// Errors counts hostnames the run could not check or record; the next
	// run tries again, and none of them starts or advances a grace period.
	Errors int
}

// Job is one configured run.
type Job struct {
	Source      registries.HostnameCheckStore
	Verifier    registries.HostnameVerifier
	Invalidator registries.Invalidator
	Auditor     Auditor
	// Grace is how long a hostname may fail before it is released;
	// DefaultGrace when <= 0.
	Grace time.Duration
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// BatchSize bounds the hostnames per run, Concurrency the lookups in
	// flight; their defaults when <= 0.
	BatchSize, Concurrency int

	checks metric.Int64Counter
}

// WithMetrics creates the job's instruments on mp and returns j. Metrics
// carry no tenant, registry or hostname labels.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	j.checks, _ = mp.Meter("kurra/registries/hostnamecheck").Int64Counter("registries.hostnamecheck.checks",
		metric.WithDescription("Rechecks of custom registry hostnames, by result (passed, failing, released, gone, error)"))
	return j
}

func (j *Job) count(ctx context.Context, result string) {
	j.checks.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

// Run rechecks the verified hostnames, the least recently confirmed first.
// It is idempotent, so concurrent runs on several instances are safe, and a
// hostname that cannot be checked is counted and left for the next run. The
// error is non-nil only when the work list cannot be read or ctx ends.
func (j *Job) Run(ctx context.Context) (Result, error) {
	// Before any goroutine starts: the workers only read it.
	if j.checks == nil {
		j.WithMetrics(metricnoop.NewMeterProvider())
	}
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	limit, workers, grace := j.BatchSize, j.Concurrency, j.Grace
	if limit <= 0 {
		limit = DefaultBatchSize
	}
	if workers <= 0 {
		workers = DefaultConcurrency
	}
	if grace <= 0 {
		grace = DefaultGrace
	}

	names, err := j.Source.ListVerifiedHostnames(ctx, limit)
	if err != nil {
		slog.ErrorContext(ctx, "registry hostnames: list verified hostnames failed", "err", err)
		return Result{}, err
	}

	var (
		mu  sync.Mutex
		res Result
		wg  sync.WaitGroup
		sem = make(chan struct{}, workers)
	)
	res.Checked = len(names)
	for _, n := range names {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			outcome := j.check(ctx, n, now(), grace)
			mu.Lock()
			defer mu.Unlock()
			switch outcome {
			case registries.HostnameCheckPassed:
				res.Passed++
			case registries.HostnameCheckFailing:
				res.Failing++
			case registries.HostnameCheckReleased:
				res.Released++
			case registries.HostnameCheckGone:
				res.Gone++
			default:
				res.Errors++
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if res.Checked > 0 {
		slog.InfoContext(ctx, "registry hostnames: run finished", "checked", res.Checked, "passed", res.Passed,
			"failing", res.Failing, "released", res.Released, "gone", res.Gone, "errors", res.Errors)
	}
	return res, nil
}

// check verifies one hostname and records the result. It returns "" when it
// could not.
func (j *Job) check(ctx context.Context, n registries.VerifiedHostname, at time.Time, grace time.Duration) registries.HostnameCheckOutcome {
	err := j.Verifier.Verify(ctx, n.TenantID, n.Hostname, n.Platform)
	passed := err == nil
	if !passed && !errors.Is(err, registries.ErrHostnameUnverified) {
		// Not an answer about the name (a rate limit, a cancelled run).
		j.count(ctx, "error")
		slog.WarnContext(ctx, "registry hostnames: check did not complete", "registry_id", n.RegistryID, "err", err)
		return ""
	}

	res, err := j.Source.RecordHostnameCheck(ctx, n.Hostname, passed, at, grace)
	if err != nil {
		j.count(ctx, "error")
		slog.WarnContext(ctx, "registry hostnames: recording a check failed", "registry_id", n.RegistryID, "err", err)
		return ""
	}
	j.count(ctx, string(res.Outcome))

	switch res.Outcome {
	case registries.HostnameCheckFailing:
		if res.NewlyFailing {
			j.audit(ctx, audit.ActionRegistryHostnameVerifyFailed, res.Registry, n.Hostname, nil)
			slog.WarnContext(ctx, "registry hostnames: hostname no longer points at its registry",
				"registry_id", n.RegistryID, "tenant_id", n.TenantID)
		}
	case registries.HostnameCheckReleased:
		if j.Invalidator != nil {
			j.Invalidator.Invalidate(res.Registry)
		}
		j.audit(ctx, audit.ActionRegistryHostnameRelease, res.Registry, n.Hostname, map[string]any{"reason": "verification_lapsed", "was_primary": res.Primary})
		slog.WarnContext(ctx, "registry hostnames: hostname released after failing verification",
			"registry_id", n.RegistryID, "tenant_id", n.TenantID, "was_primary", res.Primary)
	}
	return res.Outcome
}

// audit records action for hostname on r, with extra merged into the metadata.
func (j *Job) audit(ctx context.Context, action string, r registries.Registry, hostname string, extra map[string]any) {
	if j.Auditor == nil {
		return
	}
	meta := map[string]any{"registry_id": r.ID, "hostname": hostname}
	maps.Copy(meta, extra)
	err := j.Auditor.Record(ctx, audit.Event{
		Actor:    Actor,
		Action:   action,
		TenantID: r.TenantID,
		Metadata: meta,
	})
	if err != nil {
		slog.WarnContext(ctx, "registry hostnames: audit record failed", "registry_id", r.ID, "err", err)
	}
}
