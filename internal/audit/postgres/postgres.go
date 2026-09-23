// Package postgres is the PostgreSQL implementation of audit.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/audit"
)

// Store implements audit.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
// Insert-only: there is no Update/Delete/Get/List method, enforcing
// audit_events' immutability structurally, not just by convention.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) Record(ctx context.Context, e audit.Event) error {
	row := &dbAuditEvent{
		TenantID:       e.TenantID,
		OrganizationID: e.OrganizationID,
		Actor:          e.Actor,
		Action:         e.Action,
		Artifact:       e.Artifact,
		Detail:         e.Detail,
	}
	_, err := s.db.NewInsert().Model(row).Exec(ctx)
	return err
}

var _ audit.Store = (*Store)(nil)
