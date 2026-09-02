// Package postgres is the PostgreSQL implementation of githubauth.Store.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/githubauth"
)

type dbIdentity struct {
	bun.BaseModel `bun:"table:github_identities,alias:gi"`

	ExternalSubject string    `bun:"external_subject,pk"`
	ExternalLogin   string    `bun:"external_login,notnull"`
	Name            string    `bun:"name,notnull"`
	AvatarURL       string    `bun:"avatar_url,notnull"`
	TenancyUserID   string    `bun:"tenancy_user_id,notnull"`
	CreatedAt       time.Time `bun:"created_at,notnull,default:now()"`
}

func (i dbIdentity) toDomain() githubauth.Identity {
	return githubauth.Identity{
		ExternalSubject: i.ExternalSubject,
		ExternalLogin:   i.ExternalLogin,
		Name:            i.Name,
		AvatarURL:       i.AvatarURL,
		TenancyUserID:   i.TenancyUserID,
		CreatedAt:       i.CreatedAt,
	}
}

// Store implements githubauth.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema
// (including this package's own migration — see
// internal/db/migrations/20260901110000_github_identities.tx.up.sql).
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) GetIdentity(ctx context.Context, externalSubject string) (githubauth.Identity, error) {
	row := new(dbIdentity)
	err := s.db.NewSelect().Model(row).Where("external_subject = ?", externalSubject).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return githubauth.Identity{}, githubauth.ErrNotFound
	}
	if err != nil {
		return githubauth.Identity{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetIdentityByUserID(ctx context.Context, tenancyUserID string) (githubauth.Identity, error) {
	row := new(dbIdentity)
	err := s.db.NewSelect().Model(row).Where("tenancy_user_id = ?", tenancyUserID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return githubauth.Identity{}, githubauth.ErrNotFound
	}
	if err != nil {
		return githubauth.Identity{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) CreateIdentity(ctx context.Context, externalSubject, tenancyUserID string, profile githubauth.Profile) (githubauth.Identity, error) {
	row := &dbIdentity{
		ExternalSubject: externalSubject,
		TenancyUserID:   tenancyUserID,
		ExternalLogin:   profile.Login,
		Name:            profile.Name,
		AvatarURL:       profile.AvatarURL,
	}
	if _, err := s.db.NewInsert().Model(row).Returning("*").Exec(ctx); err != nil {
		return githubauth.Identity{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) UpdateProfile(ctx context.Context, externalSubject string, profile githubauth.Profile) error {
	_, err := s.db.NewUpdate().Model((*dbIdentity)(nil)).
		Set("external_login = ?", profile.Login).
		Set("name = ?", profile.Name).
		Set("avatar_url = ?", profile.AvatarURL).
		Where("external_subject = ?", externalSubject).
		Exec(ctx)
	return err
}

var _ githubauth.Store = (*Store)(nil)
