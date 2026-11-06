package homebrewpackage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const (
	// SeedInterval is how often the seed job asks for a new formula.jws.json.
	// An unchanged file costs one 304.
	SeedInterval = time.Hour
	// CheckInterval is how often the seed and advisory jobs look whether a run
	// is due: one is once a homebrew registry exists and the file was last
	// verified more than SeedInterval ago, or never. So the first homebrew
	// registry is seeded within minutes, not at the next hour.
	CheckInterval = 5 * time.Minute
	// bodyRetention is how long an index body no tag names is kept before the
	// sweep removes it, so one written just before its tag row survives.
	bodyRetention = 24 * time.Hour
	// loggedConflicts caps the conflicts one run logs by digest.
	loggedConflicts = 20

	workerTimeout      = 10 * time.Minute
	bookkeepingTimeout = 10 * time.Second
	gaugeReadTimeout   = 5 * time.Second
)

// Seed run outcomes, the "result" attribute of the runs counter.
const (
	resultApplied     = "applied"
	resultNotModified = "not_modified"
	resultUnchanged   = "unchanged" // a 200 with the payload already applied
	resultIdle        = "idle"      // no homebrew registry exists, so nothing was fetched
	resultFresh       = "fresh"     // verified within SeedInterval, so nothing was fetched
	resultFailed      = "failed"    // a transient failure; River retries
	resultRejected    = "rejected"  // a file that must not be applied; the job is cancelled
)

var (
	// ErrNoFormulae is returned for verified metadata that lists no bottles.
	ErrNoFormulae = errors.New("homebrew formula metadata lists no bottles")
	// ErrMalformedMetadata is returned for a verified payload that is not a
	// formula list.
	ErrMalformedMetadata = errors.New("homebrew formula metadata malformed")
)

// SeedArgs is the job that seeds the digest map from formula.jws.json. It has
// no arguments.
type SeedArgs struct{}

func (SeedArgs) Kind() string { return "homebrew.seed" }

// InsertOpts sets MaxAttempts 3 and a uniqueness that counts only jobs still
// queued or running, as the other feed jobs do.
func (SeedArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable,
				rivertype.JobStatePending,
				rivertype.JobStateRunning,
				rivertype.JobStateScheduled,
				rivertype.JobStateRetryable,
			},
		},
	}
}

// Metrics reports seed and advisory feed health. A nil *Metrics records
// nothing.
type Metrics struct {
	runs         metric.Int64Counter
	advisoryRuns metric.Int64Counter
}

// NewMetrics registers the instruments on mp. The gauges read the store when
// metrics are collected: the age of the verified formula metadata while a
// homebrew registry exists, and how many digest conflicts are recorded, which
// should always be zero.
func NewMetrics(mp metric.MeterProvider, store Store) (*Metrics, error) {
	meter := mp.Meter("kurra/homebrew")
	m := &Metrics{}
	var err error
	if m.runs, err = meter.Int64Counter("homebrew.seed.runs",
		metric.WithDescription("Homebrew digest map seed runs by result")); err != nil {
		return nil, fmt.Errorf("homebrew: runs counter: %w", err)
	}
	if m.advisoryRuns, err = meter.Int64Counter("homebrew.advisories.runs",
		metric.WithDescription("Homebrew advisory feed runs by result")); err != nil {
		return nil, fmt.Errorf("homebrew: advisory runs counter: %w", err)
	}
	_, err = meter.Float64ObservableGauge("homebrew.seed.seconds_since_verified",
		metric.WithUnit("s"),
		metric.WithDescription("Seconds since the signed formula metadata was last verified"),
		metric.WithFloat64Callback(func(ctx context.Context, o metric.Float64Observer) error {
			ctx, cancel := context.WithTimeout(ctx, gaugeReadTimeout)
			defer cancel()
			// A deployment without homebrew registries fetches nothing, so it
			// has no age to report.
			if inUse, err := store.InUse(ctx); err != nil || !inUse {
				return err
			}
			g, ok, err := store.Generation(ctx, FormulaFile)
			if err != nil {
				return err
			}
			if ok {
				o.Observe(time.Since(g.VerifiedAt).Seconds())
			}
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("homebrew: seconds since verified gauge: %w", err)
	}
	_, err = meter.Int64ObservableGauge("homebrew.bottle_conflicts",
		metric.WithDescription("Bottle digests seen with two identities; each is refused"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			ctx, cancel := context.WithTimeout(ctx, gaugeReadTimeout)
			defer cancel()
			n, err := store.ConflictCount(ctx)
			if err != nil {
				return err
			}
			o.Observe(n)
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("homebrew: conflicts gauge: %w", err)
	}
	return m, nil
}

func (m *Metrics) run(ctx context.Context, result string) {
	if m == nil {
		return
	}
	m.runs.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *Metrics) advisoryRun(ctx context.Context, result string) {
	if m == nil {
		return
	}
	m.advisoryRuns.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

// SeedWorker keeps the digest map current from the signed formula metadata,
// and sweeps index bodies nothing names any more.
type SeedWorker struct {
	river.WorkerDefaults[SeedArgs]

	Store  Store
	Client *MetadataClient
	// Indexes, when set, reads portable Ruby's indexes from ghcr.io.
	Indexes IndexFetcher
	Metrics *Metrics
	Logger  *slog.Logger
	// Now is overridable by tests.
	Now func() time.Time

	indexed preindexed
}

var _ river.Worker[SeedArgs] = (*SeedWorker)(nil)

func (w *SeedWorker) Timeout(*river.Job[SeedArgs]) time.Duration { return workerTimeout }

func (w *SeedWorker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *SeedWorker) logger() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

// rejected reports metadata that must not be applied. Retrying would fetch the
// same file, so Work cancels the job; the next tick tries again.
func rejected(err error) bool {
	return errors.Is(err, ErrSignature) || errors.Is(err, ErrNoFormulae) || errors.Is(err, ErrMalformedMetadata) || errors.Is(err, ErrMetadataTooLarge)
}

func (w *SeedWorker) Work(ctx context.Context, _ *river.Job[SeedArgs]) error {
	result, err := w.seed(ctx)
	if result == resultFresh {
		return nil
	}
	// ghcr.io and formulae.brew.sh fail independently, so portable Ruby is
	// indexed whatever the seed came to, unless nothing is in use.
	if result != resultIdle {
		w.preindex(ctx)
		w.packagesFloor(ctx)
	}
	if err == nil {
		w.Metrics.run(ctx, result)
		w.sweep(ctx)
		return nil
	}
	result = resultFailed
	if rejected(err) {
		result = resultRejected
	}
	w.Metrics.run(ctx, result)
	w.logger().WarnContext(ctx, "homebrew: seed failed", "result", result, "err", err)
	if result == resultRejected {
		return river.JobCancel(err)
	}
	return err
}

func (w *SeedWorker) seed(ctx context.Context) (string, error) {
	inUse, err := w.Store.InUse(ctx)
	if err != nil {
		return "", err
	}
	if !inUse {
		return resultIdle, nil
	}
	prev, ok, err := w.Store.Generation(ctx, FormulaFile)
	if err != nil {
		return "", err
	}
	if ok && w.now().Sub(prev.VerifiedAt) < SeedInterval {
		return resultFresh, nil
	}
	etag := ""
	if ok {
		etag = prev.ETag
	}
	f, err := w.Client.Fetch(ctx, FormulaFile, etag)
	if err != nil {
		return "", err
	}
	if f.NotModified {
		if !ok {
			return "", fmt.Errorf("homebrew: %s answered 304 to an unconditional request", MetadataHost)
		}
		prev.VerifiedAt = w.now()
		return resultNotModified, w.Store.PublishGeneration(ctx, FormulaFile, prev)
	}
	payload, err := VerifyJWS(f.Body)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	next := Generation{ContentDigest: "sha256:" + hex.EncodeToString(sum[:]), ETag: f.ETag, LastModified: f.LastModified, VerifiedAt: w.now()}
	if ok && prev.ContentDigest == next.ContentDigest {
		// The same file from another origin, with its own validators: keep
		// them, so this origin answers the next run with a 304, but never let
		// Last-Modified step back.
		if next.LastModified.Before(prev.LastModified) {
			next.LastModified = prev.LastModified
		}
		return resultUnchanged, w.Store.PublishGeneration(ctx, FormulaFile, next)
	}
	formulae, skipped, err := ParseFormulae(payload)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMalformedMetadata, err)
	}
	if len(formulae) == 0 {
		return "", ErrNoFormulae
	}
	if skipped > 0 {
		w.logger().WarnContext(ctx, "homebrew: formula metadata entries could not be read and were skipped", "skipped", skipped, "formulae", len(formulae))
	}
	var rows []BottleRow
	for _, fm := range formulae {
		rows = append(rows, fm.Rows()...)
	}
	res, err := w.Store.PutBottles(ctx, rows)
	if err != nil {
		return "", err
	}
	w.logConflicts(ctx, res.Conflicts)
	if err := w.Store.PutFormulae(ctx, formulae); err != nil {
		return "", err
	}
	if err := w.Store.PublishGeneration(ctx, FormulaFile, next); err != nil {
		return "", err
	}
	w.logger().InfoContext(ctx, "homebrew: digest map seeded", "formulae", len(formulae), "bottles", len(rows),
		"inserted", res.Inserted, "filled", res.Filled, "conflicts", len(res.Conflicts))
	return resultApplied, nil
}

func (w *SeedWorker) logConflicts(ctx context.Context, conflicts []Conflict) {
	for i, c := range conflicts {
		if i == loggedConflicts {
			w.logger().ErrorContext(ctx, "homebrew: more bottle digest conflicts", "more", len(conflicts)-i)
			return
		}
		w.logger().ErrorContext(ctx, "homebrew: bottle digest seen with a second identity; pulls of it are refused",
			"digest", c.Digest, "existing", c.Existing, "attempted", c.Attempted)
	}
}

// sweep removes unnamed index bodies; a failure is logged and left to the
// next run.
func (w *SeedWorker) sweep(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	n, err := w.Store.SweepIndexBodies(ctx, w.now().Add(-bodyRetention))
	if err != nil {
		w.logger().WarnContext(ctx, "homebrew: index body sweep failed", "err", err)
		return
	}
	if n > 0 {
		w.logger().InfoContext(ctx, "homebrew: index bodies swept", "removed", n)
	}
}
