// Package postgres is the PostgreSQL implementation of
// nugetpackage.Store, built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/nugetpackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:nuget_packages,alias:p"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string    `bun:"tenant_id,notnull"`
	PackageID string    `bun:"package_id,notnull"`
	Unlisted  bool      `bun:"unlisted,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() nugetpackage.Package {
	return nugetpackage.Package{
		ID:        p.ID,
		TenantID:  p.TenantID,
		PackageID: p.PackageID,
		CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:nuget_package_versions,alias:v"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	PackageID     string         `bun:"package_id,notnull"`
	Version       string         `bun:"version,notnull"`
	Nuspec        map[string]any `bun:"nuspec,type:jsonb"`
	ContentDigest string         `bun:"content_digest,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() nugetpackage.Version {
	return nugetpackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		Nuspec:        v.Nuspec,
		ContentDigest: v.ContentDigest,
		SizeBytes:     v.SizeBytes,
		CreatedAt:     v.CreatedAt,
	}
}

// Store implements nugetpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) GetPackage(ctx context.Context, tenantID, id string) (nugetpackage.Package, error) {
	row := new(dbPackage)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("package_id = ?", id).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nugetpackage.Package{}, nugetpackage.ErrNotFound
	}
	if err != nil {
		return nugetpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// PublishVersion find-or-creates the package row, inserts v, then runs
// store before commit — see nugetpackage.Store. ON CONFLICT DO NOTHING makes
// concurrent first pushes wait for each other instead of failing, and a
// unique violation on the version insert is translated to ErrVersionExists.
func (s *Store) PublishVersion(ctx context.Context, tenantID, id string, v nugetpackage.Version, store func(ctx context.Context) error) (nugetpackage.Package, nugetpackage.Version, error) {
	var pkgRow dbPackage
	var verRow dbVersion

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, PackageID: id}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (tenant_id, package_id) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		if err := tx.NewSelect().Model(&pkgRow).
			Where("tenant_id = ?", tenantID).
			Where("package_id = ?", id).
			Scan(ctx); err != nil {
			return err
		}

		verRow = dbVersion{
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			Nuspec:        v.Nuspec,
			ContentDigest: v.ContentDigest,
			SizeBytes:     v.SizeBytes,
		}
		if _, err := tx.NewInsert().Model(&verRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return nugetpackage.ErrVersionExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return nugetpackage.Package{}, nugetpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, id, version string) (nugetpackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, id)
	if err != nil {
		return nugetpackage.Version{}, err
	}

	row := new(dbVersion)
	err = s.db.NewSelect().Model(row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nugetpackage.Version{}, nugetpackage.ErrNotFound
	}
	if err != nil {
		return nugetpackage.Version{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, id string) ([]nugetpackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}

	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).Where("package_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]nugetpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) DeleteVersion(ctx context.Context, tenantID, id, version string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkgRow dbPackage
		if err := tx.NewSelect().Model(&pkgRow).
			Where("tenant_id = ?", tenantID).
			Where("package_id = ?", id).
			Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nugetpackage.ErrNotFound
			}
			return err
		}

		res, err := tx.NewDelete().Model((*dbVersion)(nil)).
			Where("package_id = ?", pkgRow.ID).
			Where("version = ?", version).
			Exec(ctx)
		if err != nil {
			return err
		}
		if err := rowsAffectedOrNotFound(res); err != nil {
			return err
		}

		remaining, err := tx.NewSelect().Model((*dbVersion)(nil)).Where("package_id = ?", pkgRow.ID).Count(ctx)
		if err != nil {
			return err
		}
		if remaining > 0 {
			return nil
		}
		_, err = tx.NewDelete().Model((*dbPackage)(nil)).Where("id = ?", pkgRow.ID).Exec(ctx)
		return err
	})
}

func rowsAffectedOrNotFound(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nugetpackage.ErrNotFound
	}
	return nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ nugetpackage.Store = (*Store)(nil)
