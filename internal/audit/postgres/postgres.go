// Package postgres is the PostgreSQL implementation of audit.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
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

// Record implements audit.Store. Each row is hash-chained to the
// previous row in its own chain (see chainKey) via prev_hash/hash,
// computed and stored atomically with the insert in one transaction —
// PCI-DSS 10.5.5's "change-detection... on log data", checkable
// independently later (Store.VerifyChain/cmd/auditverify) without
// trusting this process's own runtime state.
//
// Write protocol, in order:
//  1. Acquire a transaction-scoped Postgres advisory lock keyed on this
//     chain (pg_advisory_xact_lock(hashtextextended(chainLabel, 0))).
//     This is the part a naive "SELECT ... FOR UPDATE on the current
//     last row" gets wrong: that only locks a row that already exists,
//     so it can't block a concurrent transaction about to INSERT a
//     brand-new row for the same chain — there's nothing yet to lock.
//     Two such writers could both read the same prev_hash and fork the
//     chain. An advisory lock keyed on the chain itself has no such
//     gap: it blocks the second writer's SELECT below until the first
//     writer's entire transaction (SELECT+INSERT) has committed or
//     rolled back. Transaction-scoped, so it releases itself on
//     commit/rollback — nothing to unlock manually.
//  2. With that lock held, read the chain's current head hash (empty
//     string if this chain has no rows yet).
//  3. Reserve this row's seq via an explicit nextval() call rather than
//     leaving it to the column's own INSERT-time DEFAULT — the hash
//     must be computed from seq before the row it describes is
//     written, so seq has to be known first. The row is still inserted
//     exactly once, with seq/hash already in the same INSERT's VALUES
//     list; nothing here ever updates a row after the fact (this table
//     stays insert-only end to end, same as before this feature).
//
// Historical rows recorded before this chaining existed keep
// prev_hash/hash both "" permanently — VerifyChain treats that as the
// documented cutover point, not a tamper finding.
func (s *Store) Record(ctx context.Context, e audit.Event) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		chainCol, chainVal := chainKey(e)
		chainLabel := chainCol + ":" + chainVal

		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", chainLabel); err != nil {
			return fmt.Errorf("audit: acquire chain lock: %w", err)
		}

		var prevHash string
		q := tx.NewSelect().Table("audit_events").Column("hash").Where(chainCol+" = ?", chainVal)
		if chainCol == "organization_id" {
			q = q.Where("tenant_id = ?", "")
		}
		switch err := q.OrderExpr("seq DESC").Limit(1).Scan(ctx, &prevHash); {
		case errors.Is(err, sql.ErrNoRows):
			prevHash = ""
		case err != nil:
			return fmt.Errorf("audit: read chain head: %w", err)
		}

		var seq int64
		if err := tx.QueryRowContext(ctx, "SELECT nextval('audit_events_seq_seq')").Scan(&seq); err != nil {
			return fmt.Errorf("audit: reserve seq: %w", err)
		}

		// Truncated to microsecond precision before use anywhere below —
		// Postgres's timestamptz only stores that much precision, and
		// rounds rather than truncates a finer value on the way in
		// (driver-dependent, not guaranteed to floor the way Truncate
		// does); hashing and storing the already-truncated value avoids
		// depending on that rounding behavior matching Truncate's at
		// all, for both the row itself and computeAuditHash's input.
		createdAt := time.Now().UTC().Truncate(time.Microsecond)
		hash, err := computeAuditHash(seq, chainCol, chainVal, e, createdAt, prevHash)
		if err != nil {
			return fmt.Errorf("audit: compute hash: %w", err)
		}

		row := &dbAuditEvent{
			Seq:            seq,
			TenantID:       e.TenantID,
			OrganizationID: e.OrganizationID,
			Actor:          e.Actor,
			Action:         e.Action,
			Artifact:       e.Artifact,
			Detail:         e.Detail,
			Metadata:       e.Metadata,
			CreatedAt:      createdAt,
			PrevHash:       prevHash,
			Hash:           hash,
		}
		_, err = tx.NewInsert().Model(row).Exec(ctx)
		return err
	})
}

// applyFilter adds tenant_id plus every filter dimension ListForTenant and
// ListDistinctActions share (Actor/Action/From/To) — Cursor is deliberately
// NOT handled here, since ListDistinctActions ignores it entirely (it
// answers "what actions exist", not a page of rows).
func applyFilter(q *bun.SelectQuery, tenantID string, filter audit.Filter) *bun.SelectQuery {
	q = q.Where("tenant_id = ?", tenantID)
	if filter.Actor != "" {
		q = q.Where("actor = ?", filter.Actor)
	}
	if filter.Action != "" {
		q = q.Where("action = ?", filter.Action)
	}
	if !filter.From.IsZero() {
		q = q.Where("created_at >= ?", filter.From)
	}
	if !filter.To.IsZero() {
		q = q.Where("created_at <= ?", filter.To)
	}
	return q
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

	q := applyFilter(s.db.NewSelect().Model((*dbAuditEvent)(nil)), tenantID, filter)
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
			ID:             r.ID,
			Actor:          r.Actor,
			Action:         r.Action,
			Artifact:       r.Artifact,
			Detail:         r.Detail,
			Metadata:       r.Metadata,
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

// applyOrgFilter is applyFilter's organization-scoped counterpart:
// organization_id = orgID AND tenant_id is the empty string — "events
// about this organization itself," never a tenant-scoped event that
// merely happens to belong to one of the organization's tenants (those
// stay reachable only through ListForTenant, one tenant at a time).
func applyOrgFilter(q *bun.SelectQuery, orgID string, filter audit.Filter) *bun.SelectQuery {
	q = q.Where("organization_id = ?", orgID).Where("tenant_id = ?", "")
	if filter.Actor != "" {
		q = q.Where("actor = ?", filter.Actor)
	}
	if filter.Action != "" {
		q = q.Where("action = ?", filter.Action)
	}
	if !filter.From.IsZero() {
		q = q.Where("created_at >= ?", filter.From)
	}
	if !filter.To.IsZero() {
		q = q.Where("created_at <= ?", filter.To)
	}
	return q
}

// ListForOrganization implements audit.Store. Same keyset-cursor shape
// and DESC ordering as ListForTenant — see that method's doc for the
// (created_at, id) < (cursor) proof, unchanged here.
func (s *Store) ListForOrganization(ctx context.Context, orgID string, filter audit.Filter) (audit.Page, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := applyOrgFilter(s.db.NewSelect().Model((*dbAuditEvent)(nil)), orgID, filter)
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
			ID:             r.ID,
			Actor:          r.Actor,
			Action:         r.Action,
			Artifact:       r.Artifact,
			Detail:         r.Detail,
			Metadata:       r.Metadata,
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

// ListDistinctActions implements audit.Store — see that interface
// method's doc. Zeroes filter.Action before delegating to applyFilter:
// this answers "what actions are there to filter by", so a caller who
// already picked one action must not narrow the choice list down to
// just that one. Cursor/Limit are irrelevant here regardless — this
// isn't a page of rows.
func (s *Store) ListDistinctActions(ctx context.Context, tenantID string, filter audit.Filter) ([]string, error) {
	filter.Action = ""
	q := applyFilter(s.db.NewSelect().Model((*dbAuditEvent)(nil)), tenantID, filter)

	var actions []string
	if err := q.ColumnExpr("DISTINCT action").OrderExpr("action ASC").Scan(ctx, &actions); err != nil {
		return nil, err
	}
	return actions, nil
}

// applyOrgTenantsFilter is ListForOrgTenants/ListDistinctActionsForOrgTenants'
// shared WHERE builder: tenant_id IN tenantIDs, OR'd with organization-level
// rows (organization_id = orgID AND tenant_id = ”) when includeOrgLevel —
// grouped in one clause since bun's successive Where() calls AND together by
// default and this needs an OR at the top level. bun.In on an empty
// tenantIDs produces a deliberately-false "IN (NULL)" (bun's own documented
// behavior for zero-value IN), which is correct here too: no tenants means
// no tenant-scoped rows can match, only organization-level ones (or none, if
// includeOrgLevel is also false — an org with no live tenants and no
// includeOrgLevel is an empty result set, not an error).
func applyOrgTenantsFilter(q *bun.SelectQuery, orgID string, tenantIDs []string, includeOrgLevel bool, filter audit.Filter) *bun.SelectQuery {
	switch {
	case includeOrgLevel:
		q = q.Where("(tenant_id IN (?) OR (organization_id = ? AND tenant_id = ''))", bun.List(tenantIDs), orgID)
	default:
		q = q.Where("tenant_id IN (?)", bun.List(tenantIDs))
	}
	if filter.Actor != "" {
		q = q.Where("actor = ?", filter.Actor)
	}
	if filter.Action != "" {
		q = q.Where("action = ?", filter.Action)
	}
	if !filter.From.IsZero() {
		q = q.Where("created_at >= ?", filter.From)
	}
	if !filter.To.IsZero() {
		q = q.Where("created_at <= ?", filter.To)
	}
	return q
}

// ListForOrgTenants implements audit.Store — see that interface method's
// doc for why this is one ordered scan rather than a per-tenant merge. Same
// keyset-cursor shape and DESC ordering as ListForTenant/ListForOrganization.
func (s *Store) ListForOrgTenants(ctx context.Context, organizationID string, tenantIDs []string, includeOrgLevel bool, filter audit.Filter) (audit.Page, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := applyOrgTenantsFilter(s.db.NewSelect().Model((*dbAuditEvent)(nil)), organizationID, tenantIDs, includeOrgLevel, filter)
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
			ID:             r.ID,
			Actor:          r.Actor,
			Action:         r.Action,
			Artifact:       r.Artifact,
			Detail:         r.Detail,
			Metadata:       r.Metadata,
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

// ListDistinctActionsForOrgTenants implements audit.Store — see that
// interface method's doc. Same "zero filter.Action first" reasoning as
// ListDistinctActions.
func (s *Store) ListDistinctActionsForOrgTenants(ctx context.Context, organizationID string, tenantIDs []string, includeOrgLevel bool, filter audit.Filter) ([]string, error) {
	filter.Action = ""
	q := applyOrgTenantsFilter(s.db.NewSelect().Model((*dbAuditEvent)(nil)), organizationID, tenantIDs, includeOrgLevel, filter)

	var actions []string
	if err := q.ColumnExpr("DISTINCT action").OrderExpr("action ASC").Scan(ctx, &actions); err != nil {
		return nil, err
	}
	return actions, nil
}

var _ audit.Store = (*Store)(nil)
