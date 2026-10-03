// Package postgres is the PostgreSQL implementation of
// terraformpackage.Store, built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/terraformpackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:terraform_module_packages,alias:p"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string    `bun:"tenant_id,notnull"`
	Namespace string    `bun:"namespace,notnull"`
	Name      string    `bun:"name,notnull"`
	System    string    `bun:"system,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() terraformpackage.Package {
	return terraformpackage.Package{
		ID:        p.ID,
		TenantID:  p.TenantID,
		Namespace: p.Namespace,
		Name:      p.Name,
		System:    p.System,
		CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:terraform_module_package_versions,alias:v"`

	ID            string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	PackageID     string    `bun:"package_id,notnull"`
	Version       string    `bun:"version,notnull"`
	ContentDigest string    `bun:"content_digest,notnull"`
	SizeBytes     int64     `bun:"size_bytes,notnull"`
	CreatedAt     time.Time `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() terraformpackage.Version {
	return terraformpackage.Version{ID: v.ID, Version: v.Version, ContentDigest: v.ContentDigest, SizeBytes: v.SizeBytes, CreatedAt: v.CreatedAt}
}

// Store implements terraformpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, db bun.IDB, tenantID, namespace, name, system string) (dbPackage, error) {
	var row dbPackage
	err := db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("namespace = ?", namespace).
		Where("name = ?", name).
		Where("system = ?", system).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbPackage{}, terraformpackage.ErrNotFound
	}
	return row, err
}

func (s *Store) GetPackage(ctx context.Context, tenantID, namespace, name, system string) (terraformpackage.Package, error) {
	row, err := s.getPackageRow(ctx, s.db, tenantID, namespace, name, system)
	if err != nil {
		return terraformpackage.Package{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, namespace, name, system string) ([]terraformpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, namespace, name, system)
	if err != nil {
		return nil, err
	}

	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).Where("package_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]terraformpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, namespace, name, system, version string) (terraformpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, namespace, name, system)
	if err != nil {
		return terraformpackage.Version{}, err
	}

	var row dbVersion
	err = s.db.NewSelect().Model(&row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return terraformpackage.Version{}, terraformpackage.ErrNotFound
	}
	if err != nil {
		return terraformpackage.Version{}, err
	}
	return row.toDomain(), nil
}

// PutVersion find-or-creates the package row, inserts v, then runs store
// before commit — see terraformpackage.Store. ON CONFLICT DO NOTHING makes
// concurrent first uploads wait for each other instead of failing, and a
// unique violation on the version insert is translated to
// ErrVersionExists.
func (s *Store) PutVersion(ctx context.Context, tenantID, namespace, name, system string, v terraformpackage.Version, store func(ctx context.Context) error) (terraformpackage.Package, terraformpackage.Version, error) {
	var pkgRow dbPackage
	var verRow dbVersion

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, Namespace: namespace, Name: name, System: system}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (tenant_id, namespace, name, system) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var err error
		pkgRow, err = s.getPackageRow(ctx, tx, tenantID, namespace, name, system)
		if err != nil {
			return err
		}

		verRow = dbVersion{
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			ContentDigest: v.ContentDigest,
			SizeBytes:     v.SizeBytes,
		}
		if _, err := tx.NewInsert().Model(&verRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return terraformpackage.ErrVersionExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return terraformpackage.Package{}, terraformpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ terraformpackage.Store = (*Store)(nil)
