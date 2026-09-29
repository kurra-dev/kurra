// Package postgres is the PostgreSQL implementation of
// composerupstream.Store, built on bun (github.com/uptrace/bun) —
// mirrors internal/aptupstream/postgres's shape exactly, minus the
// hostname-claim table neither ecosystem needs (slug uniqueness is a
// plain per-tenant UNIQUE constraint, see the composer_upstreams
// migration).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/composerupstream"
	"github.com/kurra-dev/kurra/internal/pagination"
)

type dbUpstream struct {
	bun.BaseModel `bun:"table:composer_upstreams,alias:u"`

	ID           string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID     string    `bun:"tenant_id,notnull"`
	Name         string    `bun:"name,notnull"`
	Slug         string    `bun:"slug,notnull"`
	UpstreamBase string    `bun:"upstream_base,notnull"`
	Kind         string    `bun:"kind,notnull"`
	CreatedAt    time.Time `bun:"created_at,notnull,default:now()"`
}

func (u dbUpstream) toDomain() composerupstream.Upstream {
	return composerupstream.Upstream{
		ID:           u.ID,
		TenantID:     u.TenantID,
		Name:         u.Name,
		Slug:         u.Slug,
		UpstreamBase: u.UpstreamBase,
		Kind:         u.Kind,
		CreatedAt:    u.CreatedAt,
	}
}

// Store implements composerupstream.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// CreateUpstream inserts the upstream row. No claim table to coordinate
// with (contrast internal/upstream/postgres.Store.CreateUpstream) — the
// schema's UNIQUE (tenant_id, slug) constraint is the only enforcement
// needed, so this is a plain insert, not a transaction.
func (s *Store) CreateUpstream(ctx context.Context, tenantID, name, slug, upstreamBase, kind string) (composerupstream.Upstream, error) {
	row := &dbUpstream{
		TenantID:     tenantID,
		Name:         name,
		Slug:         slug,
		UpstreamBase: upstreamBase,
		Kind:         kind,
	}
	_, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx)
	if err != nil {
		if isUniqueViolation(err) {
			return composerupstream.Upstream{}, composerupstream.ErrSlugTaken
		}
		return composerupstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetUpstreamBySlug(ctx context.Context, tenantID, slug string) (composerupstream.Upstream, error) {
	row := new(dbUpstream)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("slug = ?", slug).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return composerupstream.Upstream{}, composerupstream.ErrNotFound
	}
	if err != nil {
		return composerupstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

// GetUpstream is the tenant-scoped point lookup — see
// composerupstream.Store's doc on why a mismatched tenantID is folded
// into the same ErrNotFound as a nonexistent id, not a separate
// "forbidden" outcome.
func (s *Store) GetUpstream(ctx context.Context, tenantID, id string) (composerupstream.Upstream, error) {
	row := new(dbUpstream)
	err := s.db.NewSelect().Model(row).
		Where("id = ?", id).
		Where("tenant_id = ?", tenantID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return composerupstream.Upstream{}, composerupstream.ErrNotFound
	}
	if err != nil {
		return composerupstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

// ListUpstreams keyset-paginates by (created_at, id), same shape as
// internal/aptupstream/postgres.Store.ListUpstreams.
func (s *Store) ListUpstreams(ctx context.Context, tenantID string, filter composerupstream.ListFilter) (composerupstream.UpstreamPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*dbUpstream)(nil)).Where("tenant_id = ?", tenantID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return composerupstream.UpstreamPage{}, fmt.Errorf("composerupstream: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return composerupstream.UpstreamPage{}, fmt.Errorf("composerupstream: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) > (?, ?)", createdAt, id)
	}

	var rows []dbUpstream
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query — same trick internal/aptupstream/postgres's
	// ListUpstreams uses.
	if err := q.OrderExpr("created_at ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return composerupstream.UpstreamPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := composerupstream.UpstreamPage{Records: make([]composerupstream.Upstream, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

// CountUpstreams is the exact row count behind the admin API's
// per-tenant composer-upstream quota check — see
// composerupstream.Store.CountUpstreams's doc.
func (s *Store) CountUpstreams(ctx context.Context, tenantID string) (int, error) {
	return s.db.NewSelect().Model((*dbUpstream)(nil)).Where("tenant_id = ?", tenantID).Count(ctx)
}

// DeleteUpstream deletes the upstream row only — no credential cleanup
// here, see composerupstream.Store.DeleteUpstream's doc on why that's
// the caller's job now.
func (s *Store) DeleteUpstream(ctx context.Context, tenantID, id string) error {
	res, err := s.db.NewDelete().Model((*dbUpstream)(nil)).
		Where("id = ?", id).
		Where("tenant_id = ?", tenantID).
		Exec(ctx)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return composerupstream.ErrNotFound
	}
	return nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ composerupstream.Store = (*Store)(nil)
