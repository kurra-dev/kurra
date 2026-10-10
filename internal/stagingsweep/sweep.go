// Package stagingsweep is the periodic job that removes files a cold fetch
// staged and never promoted or discarded, because its process died midway.
//
// A fetch writes its bytes under <prefix>/.pending/ and removes them itself
// when it fails; only a crash leaves one behind. Nothing serves from a staged
// file, so this is housekeeping for storage cost, not a safety net.
package stagingsweep

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// DefaultMaxAge is how old a staged file must be before it is removed: well
// past the longest a single fetch may run (cache.WithUpstreamMaxFetchTime), so
// a fetch in progress is never disturbed.
const DefaultMaxAge = 6 * time.Hour

const (
	tenantPageSize = 100
	listPageSize   = 1000
)

// Tenants pages through the live tenants, by id; registries.Store satisfies it.
type Tenants interface {
	ListSeedCandidateTenants(ctx context.Context, afterID string, limit int) ([]string, error)
}

// Registries lists a tenant's registries; registries.Store satisfies it.
type Registries interface {
	List(ctx context.Context, tenantID string, filter registries.ListFilter) (registries.Page, error)
}

// Stores resolves a tenant's own store; *cache.Gateway satisfies it.
type Stores interface {
	TenantStorage(ctx context.Context, tenantID string) (storage.Store, error)
}

// Result is what one run did.
type Result struct {
	// Tenants is how many tenants the run looked at.
	Tenants int
	// Removed is how many staged files it deleted.
	Removed int
	// Failed is how many tenants it could not finish; the next run tries again.
	Failed int
}

// Job is one configured sweep.
type Job struct {
	Tenants    Tenants
	Registries Registries
	Stores     Stores
	// MaxAge is how old a staged file must be to be removed; DefaultMaxAge
	// when <= 0.
	MaxAge time.Duration
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	removed metric.Int64Counter
}

// WithMetrics creates the job's instrument on mp and returns j.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	j.removed, _ = mp.Meter("kurra/stagingsweep").Int64Counter("stagingsweep.removed",
		metric.WithDescription("Abandoned staged files removed, by result"))
	return j
}

// Run sweeps every live tenant. A tenant that fails is logged and skipped; the
// error is non-nil only when the tenant list cannot be read or ctx ends.
func (j *Job) Run(ctx context.Context) (Result, error) {
	if j.removed == nil {
		j.WithMetrics(metricnoop.NewMeterProvider())
	}
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	maxAge := j.MaxAge
	if maxAge <= 0 {
		maxAge = DefaultMaxAge
	}
	cutoff := now().Add(-maxAge)

	var res Result
	after := ""
	for {
		ids, err := j.Tenants.ListSeedCandidateTenants(ctx, after, tenantPageSize)
		if err != nil {
			return res, err
		}
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			res.Tenants++
			removed, err := j.sweepTenant(ctx, id, cutoff)
			res.Removed += removed
			switch {
			case errors.Is(err, cache.ErrBucketNotConfigured):
			case err != nil:
				res.Failed++
				slog.WarnContext(ctx, "staging sweep: tenant failed, will retry", "tenant_id", id, "err", err)
			}
		}
		if len(ids) < tenantPageSize {
			break
		}
		after = ids[len(ids)-1]
	}
	if res.Removed > 0 || res.Failed > 0 {
		slog.InfoContext(ctx, "staging sweep: run finished", "tenants", res.Tenants, "removed", res.Removed, "failed", res.Failed)
	}
	return res, nil
}

// sweepTenant removes the tenant's old staged files and reports how many.
func (j *Job) sweepTenant(ctx context.Context, tenantID string, cutoff time.Time) (int, error) {
	store, err := j.Stores.TenantStorage(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	lister, ok := store.(storage.PrefixStore)
	if !ok {
		return 0, errors.New("storage cannot list a prefix")
	}
	prefixes := []string{stagingPrefix(tenantID)}
	page, err := j.Registries.List(ctx, tenantID, registries.ListFilter{State: registries.StateActive, Limit: 1000})
	if err != nil {
		return 0, err
	}
	for _, r := range page.Records {
		prefixes = append(prefixes, stagingPrefix(r.ID))
	}

	removed := 0
	for _, prefix := range prefixes {
		cursor := ""
		for {
			objs, err := lister.ListPrefix(ctx, prefix, cursor, listPageSize)
			if err != nil {
				return removed, err
			}
			for _, o := range objs.Objects {
				if o.LastModified.IsZero() || !o.LastModified.Before(cutoff) {
					continue
				}
				if err := store.Delete(ctx, o.Key); err != nil {
					j.removed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "error")))
					return removed, err
				}
				removed++
				j.removed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "ok")))
			}
			if objs.NextCursor == "" {
				break
			}
			cursor = objs.NextCursor
		}
	}
	return removed, nil
}

func stagingPrefix(owner string) string {
	return strings.TrimSuffix(owner, "/") + "/" + storage.StagingDir + "/"
}
