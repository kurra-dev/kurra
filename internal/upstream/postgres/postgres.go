// Package postgres is the PostgreSQL implementation of upstream.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/therealgambo/cachegate/internal/upstream"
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

func (s *Store) CreateUpstream(ctx context.Context, tenantID, name, hostname, upstreamHost, ecosystem string) (upstream.Upstream, error) {
	row := &dbUpstream{
		TenantID:     tenantID,
		Name:         name,
		Hostname:     hostname,
		UpstreamHost: upstreamHost,
		Ecosystem:    ecosystem,
	}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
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

func (s *Store) ListUpstreams(ctx context.Context, tenantID string) ([]upstream.Upstream, error) {
	var rows []dbUpstream
	if err := s.db.NewSelect().Model(&rows).Where("tenant_id = ?", tenantID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]upstream.Upstream, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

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
		return upstream.ErrNotFound
	}
	return nil
}

var _ upstream.Store = (*Store)(nil)
