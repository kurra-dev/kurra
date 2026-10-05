// Package postgres is the PostgreSQL implementation of bucket.Store, built
// on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"

	"github.com/kurra-dev/kurra/internal/bucket"
	"github.com/kurra-dev/kurra/internal/credential"
)

type dbBucket struct {
	bun.BaseModel `bun:"table:tenant_storage_buckets,alias:b"`

	TenantID                  string    `bun:"tenant_id,pk"`
	Bucket                    string    `bun:"bucket,notnull"`
	Region                    string    `bun:"region,notnull"`
	AuthMode                  string    `bun:"auth_mode,notnull"`
	Endpoint                  string    `bun:"endpoint,notnull"`
	ForcePathStyle            bool      `bun:"force_path_style,notnull"`
	PublicEndpoint            string    `bun:"public_endpoint,notnull"`
	AllowPrivateEndpoint      bool      `bun:"allow_private_endpoint,notnull"`
	RoleARN                   *string   `bun:"role_arn"`
	ExternalID                *string   `bun:"external_id"`
	AccessKeyID               string    `bun:"access_key_id,notnull"`
	SecretAccessKeyCiphertext []byte    `bun:"secret_access_key_ciphertext"`
	CreatedAt                 time.Time `bun:"created_at,notnull,default:now()"`
}

func (b dbBucket) toDomain() bucket.Bucket {
	return bucket.Bucket{
		TenantID:             b.TenantID,
		Name:                 b.Bucket,
		Region:               b.Region,
		AuthMode:             bucket.AuthMode(b.AuthMode),
		Endpoint:             b.Endpoint,
		ForcePathStyle:       b.ForcePathStyle,
		PublicEndpoint:       b.PublicEndpoint,
		AllowPrivateEndpoint: b.AllowPrivateEndpoint,
		RoleARN:              strVal(b.RoleARN),
		ExternalID:           strVal(b.ExternalID),
		AccessKeyID:          b.AccessKeyID,
		CreatedAt:            b.CreatedAt,
	}
}

func (b dbBucket) toResolved() (bucket.ResolvedBucket, error) {
	var secret string
	if len(b.SecretAccessKeyCiphertext) > 0 {
		var err error
		secret, err = credential.Open(b.SecretAccessKeyCiphertext)
		if err != nil {
			return bucket.ResolvedBucket{}, err
		}
	}
	return bucket.ResolvedBucket{Bucket: b.toDomain(), SecretAccessKey: secret}, nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func strVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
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

func (s *Store) SetBucket(ctx context.Context, tenantID string, params bucket.SetBucketParams) (bucket.Bucket, error) {
	row := &dbBucket{
		TenantID:             tenantID,
		Bucket:               params.Bucket,
		Region:               params.Region,
		AuthMode:             string(params.AuthMode),
		Endpoint:             params.Endpoint,
		ForcePathStyle:       params.ForcePathStyle,
		PublicEndpoint:       params.PublicEndpoint,
		AllowPrivateEndpoint: params.AllowPrivateEndpoint,
		AccessKeyID:          params.AccessKeyID,
	}

	switch params.AuthMode {
	case bucket.AuthModeAssumeRole:
		externalID, err := bucket.GenerateExternalID()
		if err != nil {
			return bucket.Bucket{}, err
		}
		row.RoleARN = strPtr(params.RoleARN)
		row.ExternalID = strPtr(externalID)
	case bucket.AuthModeStatic:
		ciphertext, err := credential.Seal(params.SecretAccessKey)
		if err != nil {
			return bucket.Bucket{}, err
		}
		row.SecretAccessKeyCiphertext = ciphertext
	}

	// external_id is deliberately NOT in the Set(...) chain below — it's
	// only used from EXCLUDED on the very first insert, and preserved
	// unchanged across an update (see bucket.Store.SetBucket's doc). An
	// update that switches auth_mode (assume_role <-> static) still wants
	// role_arn/external_id or access_key_id/secret_access_key_ciphertext
	// to land as whatever this call computed above (including NULL for
	// the side that no longer applies), so those ARE overwritten.
	q := s.db.NewInsert().Model(row).
		On("CONFLICT (tenant_id) DO UPDATE").
		Set("bucket = EXCLUDED.bucket").
		Set("region = EXCLUDED.region").
		Set("auth_mode = EXCLUDED.auth_mode").
		Set("endpoint = EXCLUDED.endpoint").
		Set("force_path_style = EXCLUDED.force_path_style").
		Set("public_endpoint = EXCLUDED.public_endpoint").
		Set("allow_private_endpoint = EXCLUDED.allow_private_endpoint").
		Set("role_arn = EXCLUDED.role_arn").
		Set("access_key_id = EXCLUDED.access_key_id").
		Set("secret_access_key_ciphertext = EXCLUDED.secret_access_key_ciphertext")

	if params.AuthMode == bucket.AuthModeAssumeRole {
		// Preserve the existing row's external_id across an update that
		// stays in assume_role mode; only a fresh insert (or a switch
		// away from and back to assume_role) gets today's freshly
		// generated one via EXCLUDED below.
		q = q.Set("external_id = COALESCE(b.external_id, EXCLUDED.external_id)")
	} else {
		q = q.Set("external_id = EXCLUDED.external_id")
	}

	if _, err := q.Returning("*").Exec(ctx); err != nil {
		return bucket.Bucket{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) GetBucket(ctx context.Context, tenantID string) (bucket.Bucket, error) {
	row, err := s.getRow(ctx, tenantID)
	if err != nil {
		return bucket.Bucket{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ResolveBucket(ctx context.Context, tenantID string) (bucket.ResolvedBucket, error) {
	row, err := s.getRow(ctx, tenantID)
	if err != nil {
		return bucket.ResolvedBucket{}, err
	}
	return row.toResolved()
}

func (s *Store) getRow(ctx context.Context, tenantID string) (dbBucket, error) {
	row := new(dbBucket)
	err := s.db.NewSelect().Model(row).Where("tenant_id = ?", tenantID).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbBucket{}, bucket.ErrNotFound
	}
	if err != nil {
		return dbBucket{}, err
	}
	return *row, nil
}

// BucketsNamed returns every tenant's bucket config whose bucket name is name.
func (s *Store) BucketsNamed(ctx context.Context, name string) ([]bucket.Bucket, error) {
	var rows []dbBucket
	if err := s.db.NewSelect().Model(&rows).Where("bucket = ?", name).Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]bucket.Bucket, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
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
