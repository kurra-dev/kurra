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
func (l *Lineage) NoteChildren(ctx context.Context, registryID, repo string, kind oci.LineageKind, parent oci.SignedIndex, children []string) error {
	if len(children) == 0 {
		return nil
	}
	provenance, err := encodeProvenance(parent.Provenance)
	if err != nil {
		return err
	}
	_, err = l.db.ExecContext(ctx,
		`INSERT INTO oci_signed_children (tenant_id, registry_id, repo, kind, child_digest, parent_digest, signer, provenance)
		 SELECT r.tenant_id, r.id, ?, ?, c, ?, ?, ?
		   FROM registries r, unnest(?::text[]) AS c
		  WHERE r.id = ?
		 ON CONFLICT (registry_id, repo, child_digest, kind)
		 DO UPDATE SET parent_digest = EXCLUDED.parent_digest, signer = EXCLUDED.signer, provenance = EXCLUDED.provenance, noted_at = now()`,
		repo, string(kind), parent.Digest, parent.Signer, provenance, pgdialect.Array(children), registryID)
	return err
}

// SignedParent implements oci.Lineage.
func (l *Lineage) SignedParent(ctx context.Context, registryID, repo string, kind oci.LineageKind, child string) (oci.SignedIndex, bool, error) {
	var p oci.SignedIndex
	var provenance []byte
	err := l.db.QueryRowContext(ctx,
		`SELECT parent_digest, signer, provenance FROM oci_signed_children WHERE registry_id = ? AND repo = ? AND kind = ? AND child_digest = ?`,
		registryID, repo, string(kind), child).Scan(&p.Digest, &p.Signer, &provenance)
	if errors.Is(err, sql.ErrNoRows) {
		return oci.SignedIndex{}, false, nil
	}
	if err != nil {
		return oci.SignedIndex{}, false, err
	}
	p.Provenance = decodeProvenance(provenance)
	return p, true, nil
}
