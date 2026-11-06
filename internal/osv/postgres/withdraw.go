package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/osv"
)

// ModifiedByID is the modified time of every live vulnerability with a
// package in osvEcosystem, so a complete feed can write only what changed.
func (s *Store) ModifiedByID(ctx context.Context, osvEcosystem string) (map[string]time.Time, error) {
	var rows []struct {
		ID         string    `bun:"id"`
		ModifiedAt time.Time `bun:"modified_at"`
	}
	err := s.db.NewSelect().
		TableExpr("osv_vulnerabilities AS v").
		Column("v.id", "v.modified_at").
		Where("v.withdrawn_at IS NULL").
		Where("EXISTS (SELECT 1 FROM osv_affected_packages AS ap WHERE ap.vulnerability_id = v.id AND ap.osv_ecosystem = ?)", osvEcosystem).
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.ID] = r.ModifiedAt
	}
	return out, nil
}

// WithdrawAbsent withdraws, at at, every live vulnerability with a package in
// osvEcosystem whose id is not in present: the records a complete feed no
// longer carries. When more than limit would be withdrawn it withdraws none
// and returns osv.ErrTooManyWithdrawals. A withdrawn record that comes back is
// live again on its next Upsert.
func (s *Store) WithdrawAbsent(ctx context.Context, osvEcosystem string, present []string, at time.Time, limit int) (int, error) {
	var n int
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var ids []string
		err := tx.NewSelect().
			TableExpr("osv_vulnerabilities AS v").
			Column("v.id").
			Where("v.withdrawn_at IS NULL").
			Where("EXISTS (SELECT 1 FROM osv_affected_packages AS ap WHERE ap.vulnerability_id = v.id AND ap.osv_ecosystem = ?)", osvEcosystem).
			Where("NOT (v.id = ANY(?))", pgdialect.Array(dedupeNonEmpty(present))).
			For("UPDATE OF v").
			Scan(ctx, &ids)
		if err != nil {
			return err
		}
		if len(ids) > limit {
			return fmt.Errorf("%w: %d %s records, the cap is %d", osv.ErrTooManyWithdrawals, len(ids), osvEcosystem, limit)
		}
		if len(ids) == 0 {
			return nil
		}
		_, err = tx.NewUpdate().
			TableExpr("osv_vulnerabilities").
			Set("withdrawn_at = ?", at.UTC()).
			Where("id = ANY(?)", pgdialect.Array(ids)).
			Exec(ctx)
		n = len(ids)
		return err
	})
	return n, err
}
