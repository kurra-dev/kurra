// Package postgres is the PostgreSQL implementation of helmregistry.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/helmregistry"
)

type dbRegistry struct {
	bun.BaseModel `bun:"table:helm_registries,alias:r"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string    `bun:"tenant_id,notnull"`
	Name      string    `bun:"name,notnull"`
	Hostname  string    `bun:"hostname,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
}

func (r dbRegistry) toDomain() helmregistry.Registry {
	return helmregistry.Registry{
		ID:        r.ID,
		TenantID:  r.TenantID,
		Name:      r.Name,
		Hostname:  r.Hostname,
		CreatedAt: r.CreatedAt,
	}
}

// dbHostnameClaim mirrors registry_hostname_claims — the cross-table
// hostname-uniqueness ledger both this package and internal/upstream's
// postgres impl need to write to. See helmregistry's package doc.
type dbHostnameClaim struct {
	bun.BaseModel `bun:"table:registry_hostname_claims,alias:h"`

	Hostname  string    `bun:"hostname,pk"`
	TenantID  string    `bun:"tenant_id,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
}

// Store implements helmregistry.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

// CreateRegistry claims hostname and inserts the registry row in one
// transaction — a hostname already claimed (by another registry, or by a
// mirror upstream row) fails the claim insert with a unique-violation,
// which is translated to ErrHostnameTaken before either write is
// committed. This is the one place true cross-table atomicity matters:
// registry_hostname_claims.hostname is the only thing that actually
// enforces "this hostname belongs to exactly one thing" once a second
// hostname-bearing table (helm_registries) exists alongside oci_upstreams.
func (s *Store) CreateRegistry(ctx context.Context, tenantID, name, hostname string) (helmregistry.Registry, error) {
	row := &dbRegistry{TenantID: tenantID, Name: name, Hostname: hostname}

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		claim := &dbHostnameClaim{Hostname: hostname, TenantID: tenantID}
		if _, err := tx.NewInsert().Model(claim).Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return helmregistry.ErrHostnameTaken
			}
			return err
		}
		_, err := tx.NewInsert().Model(row).Returning("*").Exec(ctx)
		return err
	})
	if err != nil {
		return helmregistry.Registry{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetRegistry(ctx context.Context, tenantID, id string) (helmregistry.Registry, error) {
	row := new(dbRegistry)
	err := s.db.NewSelect().Model(row).
		Where("id = ?", id).
		Where("tenant_id = ?", tenantID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return helmregistry.Registry{}, helmregistry.ErrNotFound
	}
	if err != nil {
		return helmregistry.Registry{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetRegistryByHostname(ctx context.Context, hostname string) (helmregistry.Registry, error) {
	row := new(dbRegistry)
	err := s.db.NewSelect().Model(row).Where("hostname = ?", hostname).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return helmregistry.Registry{}, helmregistry.ErrNotFound
	}
	if err != nil {
		return helmregistry.Registry{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListRegistries(ctx context.Context, tenantID string) ([]helmregistry.Registry, error) {
	var rows []dbRegistry
	if err := s.db.NewSelect().Model(&rows).Where("tenant_id = ?", tenantID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]helmregistry.Registry, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

// DeleteRegistry deletes the registry row and its hostname claim in one
// transaction — the mirror image of CreateRegistry's atomic claim.
func (s *Store) DeleteRegistry(ctx context.Context, tenantID, id string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		row := new(dbRegistry)
		err := tx.NewSelect().Model(row).
			Where("id = ?", id).
			Where("tenant_id = ?", tenantID).
			Scan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return helmregistry.ErrNotFound
		}
		if err != nil {
			return err
		}

		if _, err := tx.NewDelete().Model((*dbRegistry)(nil)).Where("id = ?", id).Exec(ctx); err != nil {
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

var _ helmregistry.Store = (*Store)(nil)
