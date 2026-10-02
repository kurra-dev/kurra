// Package postgres is the PostgreSQL implementation of
// pypipackage.Store, built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/pypipackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:pypi_packages,alias:p"`

	ID             string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID       string    `bun:"tenant_id,notnull"`
	NormalizedName string    `bun:"normalized_name,notnull"`
	DisplayName    string    `bun:"display_name,notnull"`
	CreatedAt      time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt      time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() pypipackage.Package {
	return pypipackage.Package{
		ID:             p.ID,
		TenantID:       p.TenantID,
		NormalizedName: p.NormalizedName,
		DisplayName:    p.DisplayName,
		CreatedAt:      p.CreatedAt,
		UpdatedAt:      p.UpdatedAt,
	}
}

type dbFile struct {
	bun.BaseModel `bun:"table:pypi_package_files,alias:f"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	PackageID     string         `bun:"package_id,notnull"`
	Version       string         `bun:"version,notnull"`
	Filename      string         `bun:"filename,notnull"`
	FileType      string         `bun:"filetype,notnull"`
	Metadata      map[string]any `bun:"metadata,type:jsonb"`
	ContentDigest string         `bun:"content_digest,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
}

func (f dbFile) toDomain() pypipackage.File {
	return pypipackage.File{
		ID:            f.ID,
		Version:       f.Version,
		Filename:      f.Filename,
		FileType:      f.FileType,
		Metadata:      f.Metadata,
		ContentDigest: f.ContentDigest,
		SizeBytes:     f.SizeBytes,
		CreatedAt:     f.CreatedAt,
	}
}

// Store implements pypipackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, db bun.IDB, tenantID, normalizedName string) (dbPackage, error) {
	var row dbPackage
	err := db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("normalized_name = ?", normalizedName).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbPackage{}, pypipackage.ErrNotFound
	}
	return row, err
}

func (s *Store) GetPackage(ctx context.Context, tenantID, normalizedName string) (pypipackage.Package, error) {
	row, err := s.getPackageRow(ctx, s.db, tenantID, normalizedName)
	if err != nil {
		return pypipackage.Package{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListFiles(ctx context.Context, tenantID, normalizedName string) ([]pypipackage.File, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, normalizedName)
	if err != nil {
		return nil, err
	}

	var rows []dbFile
	if err := s.db.NewSelect().Model(&rows).Where("package_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]pypipackage.File, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetFile(ctx context.Context, tenantID, normalizedName, filename string) (pypipackage.File, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, normalizedName)
	if err != nil {
		return pypipackage.File{}, err
	}

	var row dbFile
	err = s.db.NewSelect().Model(&row).
		Where("package_id = ?", pkg.ID).
		Where("filename = ?", filename).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return pypipackage.File{}, pypipackage.ErrNotFound
	}
	if err != nil {
		return pypipackage.File{}, err
	}
	return row.toDomain(), nil
}

// PutFile find-or-creates the package row, inserts f, then runs store
// before commit — see pypipackage.Store. ON CONFLICT DO NOTHING makes
// concurrent first uploads wait for each other instead of failing, and a
// unique violation on the file insert is translated to ErrFileExists.
func (s *Store) PutFile(ctx context.Context, tenantID, normalizedName, displayName string, f pypipackage.File, store func(ctx context.Context) error) (pypipackage.Package, pypipackage.File, error) {
	var pkgRow dbPackage
	var fileRow dbFile

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, NormalizedName: normalizedName, DisplayName: displayName}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (tenant_id, normalized_name) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var err error
		if pkgRow, err = s.getPackageRow(ctx, tx, tenantID, normalizedName); err != nil {
			return err
		}

		fileRow = dbFile{
			PackageID:     pkgRow.ID,
			Version:       f.Version,
			Filename:      f.Filename,
			FileType:      f.FileType,
			Metadata:      f.Metadata,
			ContentDigest: f.ContentDigest,
			SizeBytes:     f.SizeBytes,
		}
		if _, err := tx.NewInsert().Model(&fileRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return pypipackage.ErrFileExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return pypipackage.Package{}, pypipackage.File{}, err
	}
	return pkgRow.toDomain(), fileRow.toDomain(), nil
}

func (s *Store) DeleteRelease(ctx context.Context, tenantID, normalizedName, version string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkgRow, err := s.getPackageRow(ctx, tx, tenantID, normalizedName)
		if err != nil {
			return err
		}

		res, err := tx.NewDelete().Model((*dbFile)(nil)).
			Where("package_id = ?", pkgRow.ID).
			Where("version = ?", version).
			Exec(ctx)
		if err != nil {
			return err
		}
		if err := rowsAffectedOrNotFound(res); err != nil {
			return err
		}

		remaining, err := tx.NewSelect().Model((*dbFile)(nil)).Where("package_id = ?", pkgRow.ID).Count(ctx)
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
		return pypipackage.ErrNotFound
	}
	return nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ pypipackage.Store = (*Store)(nil)
