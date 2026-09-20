// Package postgres is the PostgreSQL implementation of upstream.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/pagination"
	"github.com/kurra-dev/kurra/internal/upstream"
)

type dbUpstream struct {
	bun.BaseModel `bun:"table:oci_upstreams,alias:u"`

	ID           string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID     string    `bun:"tenant_id,notnull"`
	Name         string    `bun:"name,notnull"`
	Hostname     string    `bun:"hostname,notnull"`
	UpstreamHost string    `bun:"upstream_host,notnull"`
	Ecosystem    string    `bun:"ecosystem,notnull"`
	CreatedAt    time.Time `bun:"created_at,notnull,default:now()"`
}

// dbHostnameClaim mirrors registry_hostname_claims — the cross-table
// hostname-uniqueness ledger this package and enterprise/helmregistry's
// postgres impl both write to. See upstream.ErrHostnameTaken's doc.
type dbHostnameClaim struct {
	bun.BaseModel `bun:"table:registry_hostname_claims,alias:h"`

	Hostname  string    `bun:"hostname,pk"`
	TenantID  string    `bun:"tenant_id,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
}

func (u dbUpstream) toDomain() upstream.Upstream {
	return upstream.Upstream{
		ID:           u.ID,
		TenantID:     u.TenantID,
		Name:         u.Name,
		Hostname:     u.Hostname,
		UpstreamHost: u.UpstreamHost,
		Ecosystem:    u.Ecosystem,
		CreatedAt:    u.CreatedAt,
	}
}

// Store implements upstream.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// CreateUpstream claims hostname and inserts the upstream row in one
// transaction — the same atomic-claim pattern
// enterprise/helmregistry/postgres.Store.CreateRegistry uses, and for the
// same reason: registry_hostname_claims is the only thing that actually
// enforces "this hostname belongs to exactly one thing" once
// helm_registries exists alongside oci_upstreams (Postgres can't express
// a UNIQUE constraint across two separate tables). See
// upstream.ErrHostnameTaken.
func (s *Store) CreateUpstream(ctx context.Context, tenantID, name, hostname, upstreamHost, ecosystem string) (upstream.Upstream, error) {
	row := &dbUpstream{
		TenantID:     tenantID,
		Name:         name,
		Hostname:     hostname,
		UpstreamHost: upstreamHost,
		Ecosystem:    ecosystem,
	}

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		claim := &dbHostnameClaim{Hostname: hostname, TenantID: tenantID}
		if _, err := tx.NewInsert().Model(claim).Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return upstream.ErrHostnameTaken
			}
			return err
		}
		_, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx)
		return err
	})
	if err != nil {
		return upstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetUpstreamByHostname(ctx context.Context, hostname string) (upstream.Upstream, error) {
	row := new(dbUpstream)
	err := s.db.NewSelect().Model(row).Where("hostname = ?", hostname).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return upstream.Upstream{}, upstream.ErrNotFound
	}
	if err != nil {
		return upstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

// GetUpstream is the tenant-scoped point lookup — see upstream.Store's
// doc on why a mismatched tenantID is folded into the same ErrNotFound
// as a nonexistent id, not a separate "forbidden" outcome.
func (s *Store) GetUpstream(ctx context.Context, tenantID, id string) (upstream.Upstream, error) {
	row := new(dbUpstream)
	err := s.db.NewSelect().Model(row).
		Where("id = ?", id).
		Where("tenant_id = ?", tenantID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return upstream.Upstream{}, upstream.ErrNotFound
	}
	if err != nil {
		return upstream.Upstream{}, err
	}
	return row.toDomain(), nil
}

// ListUpstreams keyset-paginates by (created_at, id) — id as the
// tiebreaker since created_at alone isn't unique (two upstreams can be
// created in the same instant). filter.Cursor, when set, is the opaque
// cursor a prior UpstreamPage.NextCursor returned.
func (s *Store) ListUpstreams(ctx context.Context, tenantID string, filter upstream.ListFilter) (upstream.UpstreamPage, error) {
	limit := pagination.BoundLimit(filter.Limit, pagination.DefaultLimit, pagination.MaxLimit)

	q := s.db.NewSelect().Model((*dbUpstream)(nil)).Where("tenant_id = ?", tenantID)
	if filter.Cursor != "" {
		fields, id, err := pagination.DecodeUUIDTiebreak(filter.Cursor, 2)
		if err != nil {
			return upstream.UpstreamPage{}, fmt.Errorf("upstream: %w", err)
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fields[0])
		if err != nil {
			return upstream.UpstreamPage{}, fmt.Errorf("upstream: %w", pagination.ErrInvalidCursor)
		}
		q = q.Where("(created_at, id) > (?, ?)", createdAt, id)
	}

	var rows []dbUpstream
	// Fetch one extra row to learn whether there's a next page without a
	// separate COUNT query — same trick internal/catalog/postgres's List
	// uses.
	if err := q.OrderExpr("created_at ASC, id ASC").Limit(limit+1).Scan(ctx, &rows); err != nil {
		return upstream.UpstreamPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}

	page := upstream.UpstreamPage{Records: make([]upstream.Upstream, len(rows)), HasMore: hasMore}
	for i, r := range rows {
		page.Records[i] = r.toDomain()
	}
	if hasMore {
		last := rows[len(rows)-1]
		page.NextCursor = pagination.Encode(last.CreatedAt.Format(time.RFC3339Nano), last.ID)
	}
	return page, nil
}

// CountUpstreams is the exact row count behind api.HostnameQuotaOK's
// quota check — see upstream.Store.CountUpstreams's doc on why this is a
// dedicated count, not len(ListUpstreams results).
func (s *Store) CountUpstreams(ctx context.Context, tenantID string) (int, error) {
	return s.db.NewSelect().Model((*dbUpstream)(nil)).Where("tenant_id = ?", tenantID).Count(ctx)
}

// DeleteUpstream deletes the upstream row and its hostname claim in one
// transaction — the mirror image of CreateUpstream's atomic claim.
func (s *Store) DeleteUpstream(ctx context.Context, tenantID, id string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := new(dbUpstream)
		err := tx.NewSelect().Model(row).
			Where("id = ?", id).
			Where("tenant_id = ?", tenantID).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return upstream.ErrNotFound
		}
		if err != nil {
			return err
		}

		if _, err := tx.NewDelete().Model((*dbUpstream)(nil)).Where("id = ?", id).Exec(ctx); err != nil {
			return err
		}
		_, err = tx.NewDelete().Model((*dbHostnameClaim)(nil)).Where("hostname = ?", row.Hostname).Exec(ctx)
		return err
	})
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505) — as opposed to any other integrity-constraint error
// pgdriver.Error.IntegrityViolation() would also report true for.
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ upstream.Store = (*Store)(nil)
