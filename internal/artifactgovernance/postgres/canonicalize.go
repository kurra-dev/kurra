package postgres

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/artifactgovernance"
)

var _ artifactgovernance.OverrideCanonicalizer = (*Store)(nil)

// CanonicalizeOverrides rewrites every override stored under another spelling
// than artifactgovernance.CanonicalKey's, which never matches, and returns what
// it did. Where several spellings name one package, one override is kept: one
// in force before an expired one, a block before an allow, then the newest.
//
// It runs at each start, and not as a migration, because a replica of an older
// version can still write such a row while an upgrade rolls out.
func (s *Store) CanonicalizeOverrides(ctx context.Context) ([]artifactgovernance.Respelled, error) {
	// Nearly always there is nothing to do, and no lock to take.
	if changes, err := respellings(ctx, s.db); err != nil || len(changes) == 0 {
		return nil, err
	}
	var changes []artifactgovernance.Respelled
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		// Keeps out writers, and another replica doing the same; not readers.
		if _, err := tx.ExecContext(ctx, "LOCK TABLE artifact_governance_overrides IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		var err error
		if changes, err = respellings(ctx, tx); err != nil {
			return err
		}
		for _, c := range changes {
			if c.Dropped {
				if _, err := tx.NewDelete().Model((*dbOverride)(nil)).Where("id = ?", c.ID).Exec(ctx); err != nil {
					return err
				}
			}
		}
		for _, c := range changes {
			if !c.Dropped {
				if _, err := tx.NewUpdate().Model((*dbOverride)(nil)).
					Set("name = ?", c.Name).Set("version = ?", strPtr(c.Version)).
					Where("id = ?", c.ID).Exec(ctx); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changes, nil
}

// respellings reads every override and plans CanonicalizeOverrides.
func respellings(ctx context.Context, db bun.IDB) ([]artifactgovernance.Respelled, error) {
	var rows []dbOverride
	if err := db.NewSelect().Model(&rows).Order("id").Scan(ctx); err != nil {
		return nil, err
	}
	stored := make([]artifactgovernance.StoredOverride, len(rows))
	for i, r := range rows {
		stored[i] = artifactgovernance.StoredOverride{ID: r.ID, TenantID: r.TenantID, Override: r.toDomain()}
	}
	return artifactgovernance.PlanRespelling(stored), nil
}
