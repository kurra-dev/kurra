package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"

	"github.com/kurra-dev/kurra/internal/registry/oci"
)

// Lineage implements oci.Lineage against the database.
type Lineage struct{ db *bun.DB }

// NewLineage wraps an already-connected, already-migrated database.
func NewLineage(database *bun.DB) *Lineage { return &Lineage{db: database} }

var _ oci.Lineage = (*Lineage)(nil)

// NoteChildren implements oci.Lineage. The tenant is the registry's own.
func (l *Lineage) NoteChildren(ctx context.Context, registryID, repo string, kind oci.LineageKind, parent, signer string, children []string) error {
	if len(children) == 0 {
		return nil
	}
	_, err := l.db.ExecContext(ctx,
		`INSERT INTO oci_signed_children (tenant_id, registry_id, repo, kind, child_digest, parent_digest, signer)
		 SELECT r.tenant_id, r.id, ?, ?, c, ?, ?
		   FROM registries r, unnest(?::text[]) AS c
		  WHERE r.id = ?
		 ON CONFLICT (registry_id, repo, child_digest, kind)
		 DO UPDATE SET parent_digest = EXCLUDED.parent_digest, signer = EXCLUDED.signer, noted_at = now()`,
		repo, string(kind), parent, signer, pgdialect.Array(children), registryID)
	return err
}

// SignedParent implements oci.Lineage.
func (l *Lineage) SignedParent(ctx context.Context, registryID, repo string, kind oci.LineageKind, child string) (string, string, bool, error) {
	var parent, signer string
	err := l.db.QueryRowContext(ctx,
		`SELECT parent_digest, signer FROM oci_signed_children WHERE registry_id = ? AND repo = ? AND kind = ? AND child_digest = ?`,
		registryID, repo, string(kind), child).Scan(&parent, &signer)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return parent, signer, true, nil
}
