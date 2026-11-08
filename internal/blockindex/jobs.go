package blockindex

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
)

// ResolvedRetention is how long a resolved entry is kept before PruneWorker
// deletes it.
const ResolvedRetention = 30 * 24 * time.Hour

const recheckPageSize = 200

// RecheckArgs re-evaluates every open entry a Rechecker can evaluate.
type RecheckArgs struct{}

func (RecheckArgs) Kind() string { return "blockindex.recheck" }

func (RecheckArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 3} }

// RecheckWorker resolves entries whose release age has passed, then moves
// each open entry a Rechecker (optional) evaluates to the status its gate
// now gives it: resolved when the artifact is no longer refused, excepted
// when an exception covers it, active otherwise. Entries for an artifact a
// pull never retries are otherwise never revisited.
type RecheckWorker struct {
	river.WorkerDefaults[RecheckArgs]

	Store     Store
	Rechecker Rechecker
	// OrgOf resolves a tenant's organization, for entitlement checks.
	OrgOf  func(ctx context.Context, tenantID string) (string, error)
	Logger *slog.Logger
}

func (w *RecheckWorker) Timeout(*river.Job[RecheckArgs]) time.Duration { return 30 * time.Minute }

func (w *RecheckWorker) Work(ctx context.Context, _ *river.Job[RecheckArgs]) error {
	if _, err := w.Store.ResolveAged(ctx, time.Now()); err != nil {
		return err
	}
	if w.Rechecker == nil {
		return nil
	}
	orgs := map[string]string{}
	var after string
	var checked, changed, failed int
	for {
		entries, err := w.Store.ListOpen(ctx, w.Rechecker.Gates(), after, recheckPageSize)
		if err != nil {
			return err
		}
		for _, e := range entries {
			orgID, ok := orgs[e.TenantID]
			if !ok {
				if orgID, err = w.OrgOf(ctx, e.TenantID); err != nil {
					return fmt.Errorf("blockindex: organization of tenant %s: %w", e.TenantID, err)
				}
				orgs[e.TenantID] = orgID
			}
			updated, err := Recheck(ctx, w.Store, w.Rechecker, orgID, e, "")
			checked++
			if err != nil {
				failed++
				w.log().WarnContext(ctx, "blockindex: recheck entry", "entry_id", e.ID, "gate", e.Gate, "err", err)
				continue
			}
			if updated.Status != e.Status {
				changed++
			}
		}
		if len(entries) < recheckPageSize {
			break
		}
		after = entries[len(entries)-1].ID
	}
	w.log().InfoContext(ctx, "blockindex: recheck finished", "checked", checked, "changed", changed, "failed", failed)
	return nil
}

func (w *RecheckWorker) log() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

// PruneArgs deletes entries resolved longer ago than ResolvedRetention.
type PruneArgs struct{}

func (PruneArgs) Kind() string { return "blockindex.prune" }

func (PruneArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 3} }

type PruneWorker struct {
	river.WorkerDefaults[PruneArgs]

	Store Store
}

func (w *PruneWorker) Work(ctx context.Context, _ *river.Job[PruneArgs]) error {
	_, err := w.Store.PruneResolved(ctx, time.Now().Add(-ResolvedRetention))
	return err
}
