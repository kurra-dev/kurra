// Package postgres is the PostgreSQL implementation of
// gomodpackage.Store, built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/gomodpackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:go_modules,alias:p"`

	ID            string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID      string    `bun:"tenant_id,notnull"`
	EscapedModule string    `bun:"escaped_module,notnull"`
	CreatedAt     time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt     time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() gomodpackage.Package {
	return gomodpackage.Package{ID: p.ID, TenantID: p.TenantID, EscapedModule: p.EscapedModule, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:go_module_versions,alias:v"`

	ID            string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	ModuleID      string    `bun:"module_id,notnull"`
	Version       string    `bun:"version,notnull"`
	GoModContent  string    `bun:"go_mod_content,notnull"`
	ContentDigest string    `bun:"content_digest,notnull"`
	SizeBytes     int64     `bun:"size_bytes,notnull"`
	CreatedAt     time.Time `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() gomodpackage.Version {
	return gomodpackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		GoModContent:  v.GoModContent,
		ContentDigest: v.ContentDigest,
		SizeBytes:     v.SizeBytes,
		CreatedAt:     v.CreatedAt,
	}
}

// Store implements gomodpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, db bun.IDB, tenantID, escapedModule string) (dbPackage, error) {
	var row dbPackage
	err := db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("escaped_module = ?", escapedModule).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbPackage{}, gomodpackage.ErrNotFound
	}
	return row, err
}

func (s *Store) GetPackage(ctx context.Context, tenantID, escapedModule string) (gomodpackage.Package, error) {
	row, err := s.getPackageRow(ctx, s.db, tenantID, escapedModule)
	if err != nil {
		return gomodpackage.Package{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, escapedModule string) ([]gomodpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, escapedModule)
	if err != nil {
		return nil, err
	}

	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).Where("module_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]gomodpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, escapedModule, version string) (gomodpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, escapedModule)
	if err != nil {
		return gomodpackage.Version{}, err
	}

	var row dbVersion
	err = s.db.NewSelect().Model(&row).
		Where("module_id = ?", pkg.ID).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return gomodpackage.Version{}, gomodpackage.ErrNotFound
	}
	if err != nil {
		return gomodpackage.Version{}, err
	}
	return row.toDomain(), nil
}

// PutVersion find-or-creates the package row, inserts v, then runs store
// before commit — see gomodpackage.Store. ON CONFLICT DO NOTHING makes
// concurrent first uploads wait for each other instead of failing, and a
// unique violation on the version insert is translated to
// ErrVersionExists.
func (s *Store) PutVersion(ctx context.Context, tenantID, escapedModule string, v gomodpackage.Version, store func(ctx context.Context) error) (gomodpackage.Package, gomodpackage.Version, error) {
	var pkgRow dbPackage
	var verRow dbVersion

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, EscapedModule: escapedModule}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (tenant_id, escaped_module) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var err error
		pkgRow, err = s.getPackageRow(ctx, tx, tenantID, escapedModule)
		if err != nil {
			return err
		}

		verRow = dbVersion{
			ModuleID:      pkgRow.ID,
			Version:       v.Version,
			GoModContent:  v.GoModContent,
			ContentDigest: v.ContentDigest,
			SizeBytes:     v.SizeBytes,
		}
		if _, err := tx.NewInsert().Model(&verRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return gomodpackage.ErrVersionExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return gomodpackage.Package{}, gomodpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ gomodpackage.Store = (*Store)(nil)
