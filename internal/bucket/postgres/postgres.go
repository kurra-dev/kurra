// Package postgres is the PostgreSQL implementation of bucket.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/therealgambo/cachegate/internal/bucket"
)

type dbBucket struct {
	bun.BaseModel `bun:"table:tenant_storage_buckets,alias:b"`

	TenantID   string    `bun:"tenant_id,pk"`
	Bucket     string    `bun:"bucket,notnull"`
	Region     string    `bun:"region,notnull"`
	RoleARN    string    `bun:"role_arn,notnull"`
	ExternalID string    `bun:"external_id,notnull"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
}

func (b dbBucket) toDomain() bucket.Bucket {
	return bucket.Bucket{
		TenantID:   b.TenantID,
		Bucket:     b.Bucket,
		Region:     b.Region,
		RoleARN:    b.RoleARN,
		ExternalID: b.ExternalID,
		CreatedAt:  b.CreatedAt,
	}
}

// Store implements bucket.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) SetBucket(ctx context.Context, tenantID, bucketName, region, roleARN string) (bucket.Bucket, error) {
	externalID, err := bucket.GenerateExternalID()
	if err != nil {
		return bucket.Bucket{}, err
	}

	row := &dbBucket{
		TenantID:   tenantID,
		Bucket:     bucketName,
		Region:     region,
		RoleARN:    roleARN,
		ExternalID: externalID,
	}

	// external_id is deliberately NOT in the Set(...) chain below — it's
	// only used from EXCLUDED on the very first insert, and preserved
	// unchanged across an update (see bucket.Store.SetBucket's doc).
	q := s.db.NewInsert().Model(row).
		On("CONFLICT (tenant_id) DO UPDATE").
		Set("bucket = EXCLUDED.bucket").
		Set("region = EXCLUDED.region").
		Set("role_arn = EXCLUDED.role_arn")

	if _, err := q.Returning("*").Exec(ctx); err != nil {
		return bucket.Bucket{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetBucket(ctx context.Context, tenantID string) (bucket.Bucket, error) {
	row := new(dbBucket)
	err := s.db.NewSelect().Model(row).Where("tenant_id = ?", tenantID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return bucket.Bucket{}, bucket.ErrNotFound
	}
	if err != nil {
		return bucket.Bucket{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) DeleteBucket(ctx context.Context, tenantID string) error {
	res, err := s.db.NewDelete().Model((*dbBucket)(nil)).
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
		return bucket.ErrNotFound
	}
	return nil
}

var _ bucket.Store = (*Store)(nil)
