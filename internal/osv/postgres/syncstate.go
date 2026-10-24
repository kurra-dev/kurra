package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/osv"
)

// EnableEcosystem implements osv.Store.
func (s *Store) EnableEcosystem(ctx context.Context, osvEcosystem, kurraEcosystem string) (bool, error) {
	// last_modified_cursor is written explicitly: its column default,
	// '-infinity', cannot be read back by the driver.
	row := &dbSyncState{
		OSVEcosystem:       osvEcosystem,
		KurraEcosystem:     kurraEcosystem,
		Enabled:            true,
		LastModifiedCursor: time.Time{},
	}
	err := s.db.NewInsert().Model(row).
		On("CONFLICT (osv_ecosystem) DO UPDATE").
		Set("enabled = true").
		Set("updated_at = now()").
		Where("NOT s.enabled").
		Returning("s.osv_ecosystem").
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// DisableEcosystem implements osv.Store.
func (s *Store) DisableEcosystem(ctx context.Context, osvEcosystem string) (bool, error) {
	res, err := s.db.NewUpdate().Model((*dbSyncState)(nil)).
		Set("enabled = false").
		Set("updated_at = now()").
		Where("osv_ecosystem = ?", osvEcosystem).
		Where("enabled").
		Exec(ctx)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// RecordSync implements osv.Store.
func (s *Store) RecordSync(ctx context.Context, osvEcosystem string, p osv.SyncProgress) error {
	q := s.db.NewUpdate().Model((*dbSyncState)(nil)).
		Where("osv_ecosystem = ?", osvEcosystem)
	set := false
	// GREATEST ignores NULL, so a never-set column takes the new value.
	for _, f := range []struct {
		col string
		val *time.Time
	}{
		{"last_full_sync_at", p.LastFullSyncAt},
		{"last_delta_sync_at", p.LastDeltaSyncAt},
		{"last_modified_cursor", p.ModifiedCursor},
		{"last_checked_at", p.LastCheckedAt},
	} {
		if f.val == nil {
			continue
		}
		q = q.Set("? = GREATEST(?, ?)", bun.Ident(f.col), bun.Ident(f.col), *f.val)
		set = true
	}
	if p.BootstrapAttemptedAt != nil {
		if p.BootstrapAttemptedAt.IsZero() {
			q = q.Set("bootstrap_attempted_at = NULL")
		} else {
			q = q.Set("bootstrap_attempted_at = ?", *p.BootstrapAttemptedAt)
		}
		set = true
	}
	if p.BootstrapFailures != nil {
		q = q.Set("bootstrap_failures = ?", *p.BootstrapFailures)
		set = true
	}
	if !set {
		return nil
	}

	res, err := q.Set("updated_at = now()").Exec(ctx)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("osv sync state for %q: %w", osvEcosystem, sql.ErrNoRows)
	}
	return nil
}
