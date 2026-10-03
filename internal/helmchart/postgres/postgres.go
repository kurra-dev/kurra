// Package postgres is the PostgreSQL implementation of helmchart.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/helmchart"
)

type dbChart struct {
	bun.BaseModel `bun:"table:helm_charts,alias:c"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	RegistryID    string         `bun:"registry_id,notnull"`
	Name          string         `bun:"name,notnull"`
	Version       string         `bun:"version,notnull"`
	ContentDigest string         `bun:"content_digest,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	AppVersion    string         `bun:"app_version,notnull"`
	Description   string         `bun:"description,notnull"`
	Metadata      map[string]any `bun:"metadata,type:jsonb"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
	UpdatedAt     time.Time      `bun:"updated_at,notnull,default:now()"`
}

func (c dbChart) toDomain() helmchart.Chart {
	return helmchart.Chart{
		ID:            c.ID,
		RegistryID:    c.RegistryID,
		Name:          c.Name,
		Version:       c.Version,
		ContentDigest: c.ContentDigest,
		SizeBytes:     c.SizeBytes,
		AppVersion:    c.AppVersion,
		Description:   c.Description,
		Metadata:      c.Metadata,
		CreatedAt:     c.CreatedAt,
		UpdatedAt:     c.UpdatedAt,
	}
}

// Store implements helmchart.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) UpsertChart(ctx context.Context, registryID string, md helmchart.Metadata, contentDigest string, sizeBytes int64) (helmchart.Chart, error) {
	row := &dbChart{
		RegistryID:    registryID,
		Name:          md.Name,
		Version:       md.Version,
		ContentDigest: contentDigest,
		SizeBytes:     sizeBytes,
		AppVersion:    md.AppVersion,
		Description:   md.Description,
		Metadata:      md.Rest,
		UpdatedAt:     time.Now(),
	}

	q := s.db.NewInsert().Model(row).
		On("CONFLICT (registry_id, name, version) DO UPDATE").
		Set("content_digest = EXCLUDED.content_digest").
		Set("size_bytes = EXCLUDED.size_bytes").
		Set("app_version = EXCLUDED.app_version").
		Set("description = EXCLUDED.description").
		Set("metadata = EXCLUDED.metadata").
		Set("updated_at = EXCLUDED.updated_at")

	if _, err := q.Returning("*").Exec(ctx); err != nil {
		return helmchart.Chart{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetChart(ctx context.Context, registryID, name, version string) (helmchart.Chart, error) {
	row := new(dbChart)
	err := s.db.NewSelect().Model(row).
		Where("registry_id = ?", registryID).
		Where("name = ?", name).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return helmchart.Chart{}, helmchart.ErrNotFound
	}
	if err != nil {
		return helmchart.Chart{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListCharts(ctx context.Context, registryID string) ([]helmchart.Chart, error) {
	var rows []dbChart
	err := s.db.NewSelect().Model(&rows).
		Where("registry_id = ?", registryID).
		Order("name", "version").
		Scan(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]helmchart.Chart, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) DeleteChart(ctx context.Context, registryID, name, version string) error {
	res, err := s.db.NewDelete().Model((*dbChart)(nil)).
		Where("registry_id = ?", registryID).
		Where("name = ?", name).
		Where("version = ?", version).
		Exec(ctx)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return helmchart.ErrNotFound
	}
	return nil
}

var _ helmchart.Store = (*Store)(nil)
