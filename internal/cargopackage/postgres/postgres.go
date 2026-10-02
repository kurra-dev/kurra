// Package postgres is the PostgreSQL implementation of
// cargopackage.Store, built on bun (github.com/uptrace/bun). Mirrors
// internal/npmpackage/postgres's shape.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/cargopackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:cargo_packages,alias:p"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string    `bun:"tenant_id,notnull"`
	Name      string    `bun:"name,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() cargopackage.Package {
	return cargopackage.Package{ID: p.ID, TenantID: p.TenantID, Name: p.Name, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:cargo_package_versions,alias:v"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	PackageID     string         `bun:"package_id,notnull"`
	Version       string         `bun:"version,notnull"`
	Metadata      map[string]any `bun:"metadata,type:jsonb"`
	ContentDigest string         `bun:"content_digest,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	Yanked        bool           `bun:"yanked,notnull"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() cargopackage.Version {
	return cargopackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		Metadata:      v.Metadata,
		ContentDigest: v.ContentDigest,
		SizeBytes:     v.SizeBytes,
		Yanked:        v.Yanked,
		CreatedAt:     v.CreatedAt,
	}
}

// Store implements cargopackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) GetPackage(ctx context.Context, tenantID, name string) (cargopackage.Package, error) {
	row := new(dbPackage)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("name = ?", name).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return cargopackage.Package{}, cargopackage.ErrNotFound
	}
	if err != nil {
		return cargopackage.Package{}, err
	}
	return row.toDomain(), nil
}

// PublishVersion find-or-creates the package row, inserts v, then runs
// store before commit — see cargopackage.Store. ON CONFLICT DO NOTHING
// makes concurrent first publishes wait for each other instead of failing,
// and a unique violation on the version insert is translated to
// ErrVersionExists.
func (s *Store) PublishVersion(ctx context.Context, tenantID, name string, v cargopackage.Version, store func(ctx context.Context) error) (cargopackage.Package, cargopackage.Version, error) {
	var pkgRow dbPackage
	var verRow dbVersion

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, Name: name}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (tenant_id, name) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		if err := tx.NewSelect().Model(&pkgRow).
			Where("tenant_id = ?", tenantID).
			Where("name = ?", name).
			Scan(ctx); err != nil {
			return err
		}

		verRow = dbVersion{
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			Metadata:      v.Metadata,
			ContentDigest: v.ContentDigest,
			SizeBytes:     v.SizeBytes,
		}
		if _, err := tx.NewInsert().Model(&verRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return cargopackage.ErrVersionExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return cargopackage.Package{}, cargopackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, name, version string) (cargopackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, name)
	if err != nil {
		return cargopackage.Version{}, err
	}

	row := new(dbVersion)
	err = s.db.NewSelect().Model(row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return cargopackage.Version{}, cargopackage.ErrNotFound
	}
	if err != nil {
		return cargopackage.Version{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, name string) ([]cargopackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}

	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).Where("package_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]cargopackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) SetYanked(ctx context.Context, tenantID, name, version string, yanked bool) (cargopackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, name)
	if err != nil {
		return cargopackage.Version{}, err
	}

	row := new(dbVersion)
	res, err := s.db.NewUpdate().Model(row).
		Set("yanked = ?", yanked).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Returning("*").
		Exec(ctx)
	if err != nil {
		return cargopackage.Version{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return cargopackage.Version{}, err
	}
	if n == 0 {
		return cargopackage.Version{}, cargopackage.ErrNotFound
	}
	return row.toDomain(), nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ cargopackage.Store = (*Store)(nil)
