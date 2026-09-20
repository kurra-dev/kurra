// Package postgres is the PostgreSQL implementation of aptupstream.Store,
// built on bun (github.com/uptrace/bun) — mirrors
// internal/upstream/postgres's shape, minus the hostname-claim table apt
// doesn't need (slug uniqueness is a plain per-tenant UNIQUE constraint,
// see the apt_upstreams migration).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/aptupstream"
	"github.com/kurra-dev/kurra/internal/pagination"
)

type dbUpstream struct {
	bun.BaseModel `bun:"table:apt_upstreams,alias:u"`

	ID           string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID     string    `bun:"tenant_id,notnull"`
	Name         string    `bun:"name,notnull"`
	Slug         string    `bun:"slug,notnull"`
	UpstreamBase string    `bun:"upstream_base,notnull"`
	CreatedAt    time.Time `bun:"created_at,notnull,default:now()"`
}

func (u dbUpstream) toDomain() aptupstream.Upstream {
	return aptupstream.Upstream{
		ID:           u.ID,
		TenantID:     u.TenantID,
		Name:         u.Name,
		Slug:         u.Slug,
		UpstreamBase: u.UpstreamBase,
		CreatedAt:    u.CreatedAt,
	}
}

// Store implements aptupstream.Store against a *bun.DB opened with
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
func (s *Store) CreateUpstream(ctx context.Context, tenantID, name, slug, upstreamBase string) (aptupstream.Upstream, error) {
	row := &dbUpstream{
		TenantID:     tenantID,
		Name:         name,
		Slug:         slug,
		UpstreamBase: upstreamBase,
	}
	_, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx)
	if err != nil {
		if isUniqueViolation(err) {
			return aptupstream.Upstream{}, aptupstream.ErrSlugTaken
		}
		return aptupstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetUpstreamBySlug(ctx context.Context, tenantID, slug string) (aptupstream.Upstream, error) {
	row := new(dbUpstream)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("slug = ?", slug).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return aptupstream.Upstream{}, aptupstream.ErrNotFound
	}
	if err != nil {
		return aptupstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

// GetUpstream is the tenant-scoped point lookup — see aptupstream.Store's
// doc on why a mismatched tenantID is folded into the same ErrNotFound as
// a nonexistent id, not a separate "forbidden" outcome.
func (s *Store) GetUpstream(ctx context.Context, tenantID, id string) (aptupstream.Upstream, error) {
	row := new(dbUpstream)
	err := s.db.NewSelect().Model(row).
		Where("id = ?", id).
		Where("tenant_id = ?", tenantID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return aptupstream.Upstream{}, aptupstream.ErrNotFound
	}
	if err != nil {
		return aptupstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

// ListUpstreams keyset-paginates by (created_at, id), same shape as
// internal/upstream/postgres.Store.ListUpstreams.
func (s *Store) ListUpstreams(ctx context.Context, tenantID string, filter aptupstream.ListFilter) (aptupstream.UpstreamPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*dbUpstream)(nil)).Where("tenant_id = ?", tenantID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return aptupstream.UpstreamPage{}, fmt.Errorf("aptupstream: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return aptupstream.UpstreamPage{}, fmt.Errorf("aptupstream: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) > (?, ?)", createdAt, id)
	}

	var rows []dbUpstream
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query — same trick internal/upstream/postgres's
	// ListUpstreams uses.
	if err := q.OrderExpr("created_at ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return aptupstream.UpstreamPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := aptupstream.UpstreamPage{Records: make([]aptupstream.Upstream, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

// CountUpstreams is the exact row count behind the admin API's per-tenant
// apt-upstream quota check — see aptupstream.Store.CountUpstreams's doc.
func (s *Store) CountUpstreams(ctx context.Context, tenantID string) (int, error) {
	return s.db.NewSelect().Model((*dbUpstream)(nil)).Where("tenant_id = ?", tenantID).Count(ctx)
}

// DeleteUpstream deletes the upstream row only — no credential cleanup
// here, see aptupstream.Store.DeleteUpstream's doc on why that's the
// caller's job now.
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
		return aptupstream.ErrNotFound
	}
	return nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ aptupstream.Store = (*Store)(nil)
