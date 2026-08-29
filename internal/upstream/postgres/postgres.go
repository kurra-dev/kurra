// Package postgres is the PostgreSQL implementation of upstream.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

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

// dbHostnameClaim mirrors registry_hostname_claims — the cross-table
// hostname-uniqueness ledger this package and internal/helmregistry's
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
// internal/helmregistry/postgres.Store.CreateRegistry uses, and for the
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
