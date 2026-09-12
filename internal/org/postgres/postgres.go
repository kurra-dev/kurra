// Package postgres is the PostgreSQL implementation of org.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/org"
)

type dbOrganization struct {
	bun.BaseModel `bun:"table:organizations,alias:o"`

	ID         string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	Name       string         `bun:"name,notnull"`
	Slug       string         `bun:"slug,notnull"`
	MaxTenants int            `bun:"max_tenants,notnull"`
	Settings   map[string]any `bun:"settings,type:jsonb"`
	CreatedAt  time.Time      `bun:"created_at,notnull,default:now()"`
	DeletedAt  *time.Time     `bun:"deleted_at"`
}

// dbTenantRef mirrors just enough of internal/tenancy/postgres's tenants
// table to cascade a soft-delete onto an organization's tenants without
// importing that package's private row model — same cross-table-mirror
// pattern as dbHostnameClaim in internal/upstream/postgres.
type dbTenantRef struct {
	bun.BaseModel `bun:"table:tenants,alias:t"`

	ID             string `bun:"id,pk"`
	OrganizationID string `bun:"organization_id"`
}

func (o dbOrganization) toDomain() org.Organization {
	return org.Organization{
		ID:         o.ID,
		Name:       o.Name,
		Slug:       o.Slug,
		MaxTenants: o.MaxTenants,
		Settings:   o.Settings,
		CreatedAt:  o.CreatedAt,
	}
}

// Store implements org.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) CreateOrganization(ctx context.Context, name, slug string) (org.Organization, error) {
	row := &dbOrganization{Name: name, Slug: slug}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return org.Organization{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetOrganization(ctx context.Context, id string) (org.Organization, error) {
	row := new(dbOrganization)
	err := s.db.NewSelect().Model(row).Where("id = ? AND deleted_at IS NULL", id).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return org.Organization{}, org.ErrNotFound
	}
	if err != nil {
		return org.Organization{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) SetSettings(ctx context.Context, id string, settings map[string]any) error {
	_, err := s.db.NewUpdate().Model((*dbOrganization)(nil)).
		Set("settings = ?", settings).
		Where("id = ? AND deleted_at IS NULL", id).
		Exec(ctx)
	return err
}

func (s *Store) UpdateOrganization(ctx context.Context, id, name string) (org.Organization, error) {
	row := &dbOrganization{ID: id, Name: name}
	res, err := s.db.NewUpdate().Model(row).
		Column("name").
		Where("id = ? AND deleted_at IS NULL", id).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return org.Organization{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return org.Organization{}, org.ErrNotFound
	}
	return row.toDomain(), nil
}

// DeleteOrganization soft-deletes id and cascades the same soft-delete
// onto every live tenant under it, in one transaction — the
// non-destructive equivalent of the schema's ON DELETE CASCADE.
func (s *Store) DeleteOrganization(ctx context.Context, id string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		res, err := tx.NewUpdate().Model((*dbOrganization)(nil)).
			Set("deleted_at = now()").
			Where("id = ? AND deleted_at IS NULL", id).
			Exec(ctx)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return org.ErrNotFound
		}
		_, err = tx.NewUpdate().Model((*dbTenantRef)(nil)).
			Set("deleted_at = now()").
			Where("organization_id = ? AND deleted_at IS NULL", id).
			Exec(ctx)
		return err
	})
}

var _ org.Store = (*Store)(nil)
