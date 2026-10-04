package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/kurra-dev/kurra/internal/catalog"
)

// defaultIdlePage is the page size of ListIdle when the filter sets none.
const defaultIdlePage = 500

// escapeLike makes s match literally inside a LIKE pattern.
func escapeLike(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\', '%', '_':
			out = append(out, '\\')
		}
		out = append(out, s[i])
	}
	return string(out)
}

// ListIdle implements catalog.Pruner. A file counts only when it sits under
// the key prefix of a mirror registry of the same tenant and ecosystem.
func (s *Store) ListIdle(ctx context.Context, f catalog.IdleFilter) ([]catalog.IdleEntry, error) {
	if f.Ecosystem == "" {
		return nil, fmt.Errorf("catalog: idle listing needs an ecosystem")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = defaultIdlePage
	}
	var rows []dbCachedArtifact
	q := s.db.NewSelect().Model(&rows).
		Column("tenant_id", "storage_key").
		Where("c.ecosystem = ?", f.Ecosystem).
		Where("c.last_accessed_at < ?", f.IdleBefore).
		Where("c.storage_key > ?", f.AfterKey).
		Where(`EXISTS (SELECT 1 FROM registries r WHERE r.tenant_id = c.tenant_id AND r.kind = 'mirror'
			AND r.ecosystem = c.ecosystem AND starts_with(c.storage_key, r.id::text || '/'))`).
		OrderExpr("c.storage_key").
		Limit(limit)
	if f.TenantID != "" {
		q = q.Where("c.tenant_id = ?", f.TenantID)
	}
	if f.PathContains != "" {
		q = q.Where(`c.path LIKE ? ESCAPE '\'`, "%"+escapeLike(f.PathContains)+"%")
	}
	if f.PathExcludes != "" {
		q = q.Where(`c.path NOT LIKE ? ESCAPE '\'`, "%"+escapeLike(f.PathExcludes)+"%")
	}
	if err := q.Scan(ctx); err != nil {
		return nil, fmt.Errorf("catalog: list idle files: %w", err)
	}
	out := make([]catalog.IdleEntry, len(rows))
	for i, r := range rows {
		out[i] = catalog.IdleEntry{TenantID: r.TenantID, StorageKey: r.StorageKey}
	}
	return out, nil
}

// ForgetIdle implements catalog.Pruner.
func (s *Store) ForgetIdle(ctx context.Context, storageKey string, idleBefore time.Time) error {
	_, err := s.db.NewDelete().Model((*dbCachedArtifact)(nil)).
		Where("storage_key = ?", storageKey).
		Where("last_accessed_at < ?", idleBefore).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("catalog: forget %s: %w", storageKey, err)
	}
	return nil
}

var _ catalog.Pruner = (*Store)(nil)
