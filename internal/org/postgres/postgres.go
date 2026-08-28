// Package postgres is the PostgreSQL implementation of org.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/therealgambo/cachegate/internal/org"
)

type dbOrganization struct {
	bun.BaseModel `bun:"table:organizations,alias:o"`

	ID         string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	Name       string         `bun:"name,notnull"`
	Slug       string         `bun:"slug,notnull"`
	MaxTenants int            `bun:"max_tenants,notnull"`
	Settings   map[string]any `bun:"settings,type:jsonb"`
	CreatedAt  time.Time      `bun:"created_at,notnull,default:now()"`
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
	err := s.db.NewSelect().Model(row).Where("id = ?", id).Scan(ctx)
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
		Where("id = ?", id).
		Exec(ctx)
	return err
}

var _ org.Store = (*Store)(nil)
