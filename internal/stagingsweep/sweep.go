// Package stagingsweep is the periodic housekeeping for writes a process died
// in the middle of: files a cold fetch staged and never promoted or discarded,
// and uploads to storage that were started and never finished.
//
// A fetch writes its bytes under <prefix>/.pending/ and removes them itself
// when it fails; only a crash leaves one behind. A write that is killed midway
// can also leave an incomplete upload (an S3 multipart upload), whose parts are
// stored but never readable. Nothing serves from either, so this is
// housekeeping for storage cost, not a safety net.
package stagingsweep

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/kurra-dev/kurra/internal/cache"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/storage"
)

// DefaultMaxAge is how old a staged file must be before it is removed: well
// past the longest a single fetch may run (cache.WithUpstreamMaxFetchTime), so
// a fetch in progress is never disturbed.
const DefaultMaxAge = 6 * time.Hour

// DefaultUploadMaxAge is how old an incomplete upload must be before it is
// aborted. An upload is the write of one file: a fetched one, which
// cache.WithUpstreamMaxFetchTime caps at 2 hours by default, or a published
// one, which only its client's progress bounds. A day is far past both, and is
// the AbortIncompleteMultipartUpload rule the deployment docs recommend.
const DefaultUploadMaxAge = 24 * time.Hour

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
	// Aborted is how many incomplete uploads it aborted.
	Aborted int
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
	// UploadMaxAge is how old an incomplete upload must be to be aborted;
	// DefaultUploadMaxAge when <= 0.
	UploadMaxAge time.Duration
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	removed metric.Int64Counter
	aborted metric.Int64Counter
}

// WithMetrics creates the job's instruments on mp and returns j.
func (j *Job) WithMetrics(mp metric.MeterProvider) *Job {
	meter := mp.Meter("kurra/stagingsweep")
	j.removed, _ = meter.Int64Counter("stagingsweep.removed",
		metric.WithDescription("Abandoned staged files removed, by result"))
	j.aborted, _ = meter.Int64Counter("stagingsweep.uploads_aborted",
		metric.WithDescription("Abandoned incomplete uploads aborted, by result"))
	return j
}

// Run removes the old staged files of every live tenant. A tenant that fails
// is logged and skipped; the error is non-nil only when the tenant list cannot
// be read or ctx ends.
func (j *Job) Run(ctx context.Context) (Result, error) {
	cutoff := j.cutoff(j.MaxAge, DefaultMaxAge)
	res, err := j.eachTenant(ctx, "staging sweep", func(ctx context.Context, id string, store storage.Store, res *Result) error {
		removed, err := j.sweepTenant(ctx, id, store, cutoff)
		res.Removed += removed
		return err
	})
	if res.Removed > 0 || res.Failed > 0 {
		slog.InfoContext(ctx, "staging sweep: run finished", "tenants", res.Tenants, "removed", res.Removed, "failed", res.Failed)
	}
	return res, err
}

// AbortUploads aborts the old incomplete uploads of every live tenant, under
// the tenant's and its registries' prefixes only. A tenant that fails is
// logged and skipped; the error is non-nil only when the tenant list cannot be
// read or ctx ends.
func (j *Job) AbortUploads(ctx context.Context) (Result, error) {
	cutoff := j.cutoff(j.UploadMaxAge, DefaultUploadMaxAge)
	res, err := j.eachTenant(ctx, "upload sweep", func(ctx context.Context, id string, store storage.Store, res *Result) error {
		aborted, err := j.abortTenantUploads(ctx, id, store, cutoff)
		res.Aborted += aborted
		return err
	})
	if res.Aborted > 0 || res.Failed > 0 {
		slog.InfoContext(ctx, "upload sweep: run finished", "tenants", res.Tenants, "aborted", res.Aborted, "failed", res.Failed)
	}
	return res, err
}

// cutoff is the time before which a file or upload is old enough to go.
func (j *Job) cutoff(maxAge, def time.Duration) time.Time {
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	if maxAge <= 0 {
		maxAge = def
	}
	return now().Add(-maxAge)
}

// eachTenant calls sweep with every live tenant's store. A tenant without a
// bucket is skipped; one whose store or sweep fails is counted and logged.
func (j *Job) eachTenant(ctx context.Context, name string, sweep func(context.Context, string, storage.Store, *Result) error) (Result, error) {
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
			store, err := j.Stores.TenantStorage(ctx, id)
			if err == nil {
				err = sweep(ctx, id, store, &res)
			}
			switch {
			case errors.Is(err, cache.ErrBucketNotConfigured):
			case err != nil:
				res.Failed++
				slog.WarnContext(ctx, name+": tenant failed, will retry", "tenant_id", id, "err", err)
			}
		}
		if len(ids) < tenantPageSize {
			break
		}
		after = ids[len(ids)-1]
	}
	return res, nil
}

// owners is the tenant and its active registries: everything that keeps
// objects under a prefix of its own id.
func (j *Job) owners(ctx context.Context, tenantID string) ([]string, error) {
	page, err := j.Registries.List(ctx, tenantID, registries.ListFilter{State: registries.StateActive, Limit: 1000})
	if err != nil {
		return nil, err
	}
	owners := []string{tenantID}
	for _, r := range page.Records {
		owners = append(owners, r.ID)
	}
	return owners, nil
}

// sweepTenant removes the tenant's old staged files and reports how many.
func (j *Job) sweepTenant(ctx context.Context, tenantID string, store storage.Store, cutoff time.Time) (int, error) {
	lister, ok := store.(storage.PrefixStore)
	if !ok {
		return 0, errors.New("storage cannot list a prefix")
	}
	owners, err := j.owners(ctx, tenantID)
	if err != nil {
		return 0, err
	}

	removed := 0
	for _, owner := range owners {
		prefix := stagingPrefix(owner)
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
					count(ctx, j.removed, "error")
					return removed, err
				}
				removed++
				count(ctx, j.removed, "ok")
			}
			if objs.NextCursor == "" {
				break
			}
			cursor = objs.NextCursor
		}
	}
	return removed, nil
}

// abortTenantUploads aborts the tenant's old incomplete uploads and reports
// how many. An upload that cannot be aborted does not stop the others; the
// tenant then fails, so the next run tries it again.
func (j *Job) abortTenantUploads(ctx context.Context, tenantID string, store storage.Store, cutoff time.Time) (int, error) {
	sweeper, ok := storage.UploadSweeperOf(store)
	if !ok {
		return 0, nil
	}
	owners, err := j.owners(ctx, tenantID)
	if err != nil {
		return 0, err
	}

	aborted, failed := 0, 0
	var firstErr error
	for _, owner := range owners {
		prefix := ownerPrefix(owner)
		cursor := ""
		for {
			page, err := sweeper.ListIncompleteUploads(ctx, prefix, cursor, cutoff)
			if err != nil {
				return aborted, err
			}
			for _, u := range page.Uploads {
				if err := ctx.Err(); err != nil {
					return aborted, err
				}
				if err := sweeper.AbortUpload(ctx, u.Key, u.UploadID); err != nil {
					count(ctx, j.aborted, "error")
					failed++
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				aborted++
				count(ctx, j.aborted, "ok")
			}
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
		}
	}
	if failed > 0 {
		return aborted, fmt.Errorf("%d uploads not aborted: %w", failed, firstErr)
	}
	return aborted, nil
}

// count adds one to c, which is nil for a job built without WithMetrics.
func count(ctx context.Context, c metric.Int64Counter, result string) {
	if c != nil {
		c.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	}
}

func ownerPrefix(owner string) string {
	return strings.TrimSuffix(owner, "/") + "/"
}

func stagingPrefix(owner string) string {
	return ownerPrefix(owner) + storage.StagingDir + "/"
}
