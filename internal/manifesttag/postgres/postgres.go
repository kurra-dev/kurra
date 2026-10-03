// Package postgres is the PostgreSQL implementation of manifesttag.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/manifesttag"
)

type dbTag struct {
	bun.BaseModel `bun:"table:helm_chart_tags,alias:t"`

	ID         string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	RegistryID string    `bun:"registry_id,notnull"`
	Repository string    `bun:"repository,notnull"`
	Tag        string    `bun:"tag,notnull"`
	Digest     string    `bun:"digest,notnull"`
	MediaType  string    `bun:"media_type,notnull"`
	SizeBytes  int64     `bun:"size_bytes,notnull"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

func (t dbTag) toDomain() manifesttag.Tag {
	return manifesttag.Tag{
		RegistryID: t.RegistryID,
		Repository: t.Repository,
		TagName:    t.Tag,
		Digest:     t.Digest,
		MediaType:  t.MediaType,
		SizeBytes:  t.SizeBytes,
		UpdatedAt:  t.UpdatedAt,
	}
}

// Store implements manifesttag.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) UpsertTag(ctx context.Context, registryID, repository, tag, digest, mediaType string, sizeBytes int64) (manifesttag.Tag, error) {
	row := &dbTag{
		RegistryID: registryID,
		Repository: repository,
		Tag:        tag,
		Digest:     digest,
		MediaType:  mediaType,
		SizeBytes:  sizeBytes,
		UpdatedAt:  time.Now(),
	}

	q := s.db.NewInsert().Model(row).
		On("CONFLICT (registry_id, repository, tag) DO UPDATE").
		Set("digest = EXCLUDED.digest").
		Set("media_type = EXCLUDED.media_type").
		Set("size_bytes = EXCLUDED.size_bytes").
		Set("updated_at = EXCLUDED.updated_at")

	if _, err := q.Returning("*").Exec(ctx); err != nil {
		return manifesttag.Tag{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ResolveTag(ctx context.Context, registryID, repository, tag string) (manifesttag.Tag, error) {
	row := new(dbTag)
	err := s.db.NewSelect().Model(row).
		Where("registry_id = ?", registryID).
		Where("repository = ?", repository).
		Where("tag = ?", tag).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return manifesttag.Tag{}, manifesttag.ErrNotFound
	}
	if err != nil {
		return manifesttag.Tag{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListTags(ctx context.Context, registryID string) ([]manifesttag.Tag, error) {
	var rows []dbTag
	err := s.db.NewSelect().Model(&rows).
		Where("registry_id = ?", registryID).
		Order("repository", "tag").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]manifesttag.Tag, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) DeleteTag(ctx context.Context, registryID, repository, tag string) error {
	res, err := s.db.NewDelete().Model((*dbTag)(nil)).
		Where("registry_id = ?", registryID).
		Where("repository = ?", repository).
		Where("tag = ?", tag).
		Exec(ctx)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return manifesttag.ErrNotFound
	}
	return nil
}

var _ manifesttag.Store = (*Store)(nil)
