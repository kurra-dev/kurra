// Package postgres is the PostgreSQL implementation of
// mavenpackage.Store, built on bun (github.com/uptrace/bun): Package ->
// Version -> File.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/mavenpackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:maven_packages,alias:p"`

	ID         string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string    `bun:"tenant_id,notnull"`
	GroupID    string    `bun:"group_id,notnull"`
	ArtifactID string    `bun:"artifact_id,notnull"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() mavenpackage.Package {
	return mavenpackage.Package{
		ID:         p.ID,
		TenantID:   p.TenantID,
		GroupID:    p.GroupID,
		ArtifactID: p.ArtifactID,
		CreatedAt:  p.CreatedAt,
		UpdatedAt:  p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:maven_package_versions,alias:v"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	PackageID string    `bun:"package_id,notnull"`
	Version   string    `bun:"version,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() mavenpackage.Version {
	return mavenpackage.Version{ID: v.ID, Version: v.Version, CreatedAt: v.CreatedAt}
}

type dbFile struct {
	bun.BaseModel `bun:"table:maven_package_files,alias:f"`

	ID            string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	VersionID     string    `bun:"version_id,notnull"`
	Path          string    `bun:"path,notnull"`
	ContentDigest string    `bun:"content_digest,notnull"`
	SHA1          string    `bun:"sha1,notnull"`
	MD5           string    `bun:"md5,notnull"`
	SizeBytes     int64     `bun:"size_bytes,notnull"`
	CreatedAt     time.Time `bun:"created_at,notnull,default:now()"`
}

func (f dbFile) toDomain() mavenpackage.File {
	return mavenpackage.File{
		ID:            f.ID,
		Path:          f.Path,
		ContentDigest: f.ContentDigest,
		SHA1:          f.SHA1,
		MD5:           f.MD5,
		SizeBytes:     f.SizeBytes,
		CreatedAt:     f.CreatedAt,
	}
}

// Store implements mavenpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, db bun.IDB, tenantID, groupID, artifactID string) (dbPackage, error) {
	var row dbPackage
	err := db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("group_id = ?", groupID).
		Where("artifact_id = ?", artifactID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbPackage{}, mavenpackage.ErrNotFound
	}
	return row, err
}

func (s *Store) GetPackage(ctx context.Context, tenantID, groupID, artifactID string) (mavenpackage.Package, error) {
	row, err := s.getPackageRow(ctx, s.db, tenantID, groupID, artifactID)
	if err != nil {
		return mavenpackage.Package{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, groupID, artifactID string) ([]mavenpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, groupID, artifactID)
	if err != nil {
		return nil, err
	}

	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).Where("package_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]mavenpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetFile(ctx context.Context, tenantID, groupID, artifactID, version, path string) (mavenpackage.File, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, groupID, artifactID)
	if err != nil {
		return mavenpackage.File{}, err
	}

	var verRow dbVersion
	err = s.db.NewSelect().Model(&verRow).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return mavenpackage.File{}, mavenpackage.ErrNotFound
	}
	if err != nil {
		return mavenpackage.File{}, err
	}

	var fileRow dbFile
	err = s.db.NewSelect().Model(&fileRow).
		Where("version_id = ?", verRow.ID).
		Where("path = ?", path).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return mavenpackage.File{}, mavenpackage.ErrNotFound
	}
	if err != nil {
		return mavenpackage.File{}, err
	}
	return fileRow.toDomain(), nil
}

// PutFile find-or-creates the package and version rows, inserts f, then
// runs store before commit — see mavenpackage.Store. ON CONFLICT DO
// NOTHING makes concurrent first deploys of a package/version wait for
// each other instead of failing, and a unique violation on the file
// insert is translated to ErrFileExists.
func (s *Store) PutFile(ctx context.Context, tenantID, groupID, artifactID, version string, f mavenpackage.File, store func(ctx context.Context) error) (mavenpackage.Package, mavenpackage.File, error) {
	var pkgRow dbPackage
	var fileRow dbFile

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, GroupID: groupID, ArtifactID: artifactID}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (tenant_id, group_id, artifact_id) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var err error
		if pkgRow, err = s.getPackageRow(ctx, tx, tenantID, groupID, artifactID); err != nil {
			return err
		}

		newVer := dbVersion{PackageID: pkgRow.ID, Version: version}
		if _, err := tx.NewInsert().Model(&newVer).On("CONFLICT (package_id, version) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var verRow dbVersion
		if err := tx.NewSelect().Model(&verRow).
			Where("package_id = ?", pkgRow.ID).
			Where("version = ?", version).
			Scan(ctx); err != nil {
			return err
		}

		fileRow = dbFile{
			VersionID:     verRow.ID,
			Path:          f.Path,
			ContentDigest: f.ContentDigest,
			SHA1:          f.SHA1,
			MD5:           f.MD5,
			SizeBytes:     f.SizeBytes,
		}
		if _, err := tx.NewInsert().Model(&fileRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return mavenpackage.ErrFileExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return mavenpackage.Package{}, mavenpackage.File{}, err
	}
	return pkgRow.toDomain(), fileRow.toDomain(), nil
}

// DeleteVersion removes every file under (groupID, artifactID, version),
// the version row, and — if nothing else remains — the package row too.
func (s *Store) DeleteVersion(ctx context.Context, tenantID, groupID, artifactID, version string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		pkgRow, err := s.getPackageRow(ctx, tx, tenantID, groupID, artifactID)
		if err != nil {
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
		return mavenpackage.ErrNotFound
	}
	return nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ mavenpackage.Store = (*Store)(nil)
