package advisory

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/riverqueue/river"

	"github.com/kurra-dev/kurra/internal/catalog"
)

// sweepPageSize bounds how many catalog.DistinctVersion rows one
// ListDistinctVersions page — and so one Resolver.Resolve call — covers
// per sweep tick. Chosen to sit in the same order of magnitude as
// Resolver's own defaultBatchSize (300): a page this size becomes exactly
// one upstream batch per page in the common case (Resolve chunks
// internally regardless, so a mismatch here is never incorrect, just
// occasionally an extra chunk). Unmeasured, like defaultBatchSize —
// revisit once there's real catalog-size data to size against.
const sweepPageSize = 300

// SweepArgs is River's job payload for the periodic npm advisory sweep —
// see internal/app/advisory_sweep.go for how it's scheduled
// (river.NewPeriodicJob on KURRA_ADVISORY_SWEEP_INTERVAL). Empty: the
// sweep always walks the whole npm catalog, there's no per-job
// parameterization.
type SweepArgs struct{}

func (SweepArgs) Kind() string { return "npm.advisory_sweep" }

// InsertOpts sets MaxAttempts: 3. Unlike enterprise/sbom's GenerateArgs
// (MaxAttempts: 5 — a user-facing job whose failure blocks a document a
// tenant is actively waiting on), a sweep tick failing has no waiting
// caller and no user-visible symptom: it's a background safety net on
// top of Resolver's own TTL-driven refresh (every live npm audit request
// still re-checks a stale pair itself, sweep or no sweep), and the next
// periodic tick (KURRA_ADVISORY_SWEEP_INTERVAL later) re-walks the whole
// catalog anyway regardless of whether this one ultimately succeeded. 3
// is enough to ride out a transient upstream blip without retrying a
// truly broken tick out to River's ~3-week default tail.
func (SweepArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3}
}

// Sweep walks every distinct npm (package, version) reader knows about —
// across every tenant, deduplicated, see catalog.Reader.
// ListDistinctVersions' doc — and re-resolves its advisories through
// resolver, one page at a time.
//
// This is plain, River-agnostic logic — no *river.Job, no job-execution
// machinery — so it's unit-testable against a fake catalog.Reader and a
// real *Resolver wired to a fake Store/FetchBatch, with no real database
// or River harness required. SweepWorker below is the thin adapter that
// runs it as an actual job.
//
// Every pair is passed to Resolver.Resolve as pairs, never passthrough:
// catalog.DistinctVersion values are always exact, already-resolved
// versions (never a semver range/specifier) — see NameVersion's doc for
// why passthrough exists at all and why these never qualify. Resolve's
// own TTL gate (see Resolver.Resolve's doc) means most pairs on most
// ticks cost nothing beyond a Store.Get — the sweep's whole value is
// being the caller that invokes Resolve on a schedule even when no live
// request would, so a package nobody's actively auditing right now still
// gets its advisories re-checked.
func Sweep(ctx context.Context, reader catalog.Reader, resolver *Resolver) error {
	var cursor string
	for {
		page, err := reader.ListDistinctVersions(ctx, EcosystemNPM, catalog.DistinctVersionFilter{
			Cursor: cursor,
			Limit:  sweepPageSize,
		})
		if err != nil {
			return fmt.Errorf("advisory: sweep: list distinct versions (cursor=%q): %w", cursor, err)
		}

		if len(page.Versions) > 0 {
			pairs := make([]NameVersion, len(page.Versions))
			for i, v := range page.Versions {
				pairs[i] = NameVersion{Name: v.Name, Version: v.Version}
			}
			if _, err := resolver.Resolve(ctx, EcosystemNPM, pairs, nil); err != nil {
				return fmt.Errorf("advisory: sweep: resolve page (cursor=%q, %d pairs): %w", cursor, len(pairs), err)
			}
		}

		if !page.HasMore {
			return nil
		}
		cursor = page.NextCursor
	}
}

// SweepWorker is the river.Worker[SweepArgs] adapter that runs Sweep as
// a real periodic job — see internal/app/advisory_sweep.go for how it's
// registered and scheduled.
type SweepWorker struct {
	river.WorkerDefaults[SweepArgs]

	Reader   catalog.Reader
	Resolver *Resolver
}

var _ river.Worker[SweepArgs] = (*SweepWorker)(nil)

func (w *SweepWorker) Work(ctx context.Context, _ *river.Job[SweepArgs]) error {
	if err := Sweep(ctx, w.Reader, w.Resolver); err != nil {
		slog.ErrorContext(ctx, "advisory: sweep failed", "err", err)
		return err
	}
	return nil
}
