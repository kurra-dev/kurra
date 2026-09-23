// Package postgres is the PostgreSQL implementation of audit.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/audit"
	"github.com/kurra-dev/kurra/internal/pagination"
)

// Store implements audit.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
// Insert-only: there is no Update/Delete method, enforcing audit_events'
// immutability structurally, not just by convention — ListForTenant is a
// read, not a mutation, so it doesn't weaken that guarantee.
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

// ListForTenant implements audit.Store — see its doc on why a read
// method doesn't compromise this table's insert-only framing. Orders
// newest first (created_at DESC, id DESC — id as the tiebreaker, same
// reasoning as every other created_at-keyset store in this codebase,
// e.g. internal/upstream/postgres.Store.ListUpstreams), unlike those
// stores' ascending walk: this is the useful default for a compliance/
// audit review UI, and it flips the cursor comparison from their `>` to
// `<`. Proof: those stores walk forward through an ASC ordering, so
// "the next page" means strictly-greater tuples. Walking forward through
// a DESC ordering instead visits tuples in *decreasing* order, so "the
// next page" — the tuples that come after the last one already
// returned, in this descending sequence — means strictly-lesser tuples:
// (created_at, id) < (last_created_at, last_id), per Postgres row-wise
// comparison semantics (row A < row B iff A's first differing column,
// left to right, is less than B's). Exercised end-to-end by
// TestStore_ListForTenant_MultiPageWalk, which asserts no row is skipped
// or duplicated across a real multi-page walk — not just that some page
// comes back non-empty.
func (s *Store) ListForTenant(ctx context.Context, tenantID string, filter audit.Filter) (audit.Page, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*dbAuditEvent)(nil)).Where("tenant_id = ?", tenantID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return audit.Page{}, fmt.Errorf("audit: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return audit.Page{}, fmt.Errorf("audit: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) < (?, ?)", createdAt, id)
	}

	var rows []dbAuditEvent
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query — same trick internal/advisory/postgres's
	// ListForTenant uses.
	if err := q.OrderExpr("created_at DESC, id DESC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return audit.Page{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := audit.Page{Rows: make([]audit.Event, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Rows[i] = audit.Event{
			Actor:          r.Actor,
			Action:         r.Action,
			Artifact:       r.Artifact,
			Detail:         r.Detail,
			TenantID:       r.TenantID,
			OrganizationID: r.OrganizationID,
			CreatedAt:      r.CreatedAt,
		}
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

var _ audit.Store = (*Store)(nil)
