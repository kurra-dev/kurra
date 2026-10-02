// Package postgres is the PostgreSQL implementation of
// composerpackage.Store, built on bun (github.com/uptrace/bun). Packages
// and versions are scoped by (upstream_id, vendor, name).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/composerpackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:composer_packages,alias:p"`

	ID         string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID   string    `bun:"tenant_id,notnull"`
	UpstreamID string    `bun:"upstream_id,notnull"`
	Vendor     string    `bun:"vendor,notnull"`
	Name       string    `bun:"name,notnull"`
	CreatedAt  time.Time `bun:"created_at,notnull,default:now()"`
	UpdatedAt  time.Time `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() composerpackage.Package {
	return composerpackage.Package{
		ID:         p.ID,
		TenantID:   p.TenantID,
		UpstreamID: p.UpstreamID,
		Vendor:     p.Vendor,
		Name:       p.Name,
		CreatedAt:  p.CreatedAt,
		UpdatedAt:  p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:composer_package_versions,alias:v"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	PackageID     string         `bun:"package_id,notnull"`
	Version       string         `bun:"version,notnull"`
	ComposerJSON  map[string]any `bun:"composer_json,type:jsonb,notnull"`
	ContentDigest string         `bun:"content_digest,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() composerpackage.Version {
	return composerpackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		ComposerJSON:  v.ComposerJSON,
		ContentDigest: v.ContentDigest,
		SizeBytes:     v.SizeBytes,
		CreatedAt:     v.CreatedAt,
	}
}

// Store implements composerpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, db bun.IDB, tenantID, upstreamID, vendor, name string) (dbPackage, error) {
	var row dbPackage
	err := db.NewSelect().Model(&row).
		Where("tenant_id = ?", tenantID).
		Where("upstream_id = ?", upstreamID).
		Where("vendor = ?", vendor).
		Where("name = ?", name).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbPackage{}, composerpackage.ErrNotFound
	}
	return row, err
}

func (s *Store) GetPackage(ctx context.Context, tenantID, upstreamID, vendor, name string) (composerpackage.Package, error) {
	row, err := s.getPackageRow(ctx, s.db, tenantID, upstreamID, vendor, name)
	if err != nil {
		return composerpackage.Package{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, upstreamID, vendor, name string) ([]composerpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, upstreamID, vendor, name)
	if err != nil {
		return nil, err
	}

	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).Where("package_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]composerpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, upstreamID, vendor, name, version string) (composerpackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, upstreamID, vendor, name)
	if err != nil {
		return composerpackage.Version{}, err
	}

	var row dbVersion
	err = s.db.NewSelect().Model(&row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return composerpackage.Version{}, composerpackage.ErrNotFound
	}
	if err != nil {
		return composerpackage.Version{}, err
	}
	return row.toDomain(), nil
}

// PutVersion find-or-creates the package row, inserts v, then runs store
// before commit — see composerpackage.Store. ON CONFLICT DO NOTHING makes
// concurrent first uploads wait for each other instead of failing, and a
// unique violation on the version insert is translated to ErrVersionExists.
func (s *Store) PutVersion(ctx context.Context, tenantID, upstreamID, vendor, name string, v composerpackage.Version, store func(ctx context.Context) error) (composerpackage.Package, composerpackage.Version, error) {
	var pkgRow dbPackage
	var verRow dbVersion

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, UpstreamID: upstreamID, Vendor: vendor, Name: name}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (upstream_id, vendor, name) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		var err error
		pkgRow, err = s.getPackageRow(ctx, tx, tenantID, upstreamID, vendor, name)
		if err != nil {
			return err
		}

		verRow = dbVersion{
			PackageID:     pkgRow.ID,
			Version:       v.Version,
			ComposerJSON:  v.ComposerJSON,
			ContentDigest: v.ContentDigest,
			SizeBytes:     v.SizeBytes,
		}
		if _, err := tx.NewInsert().Model(&verRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return composerpackage.ErrVersionExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return composerpackage.Package{}, composerpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

// HostedNames implements composerpackage.Store.
func (s *Store) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(names) == 0 {
		return out, nil
	}
	lowered := make([]string, len(names))
	for i, name := range names {
		lowered[i] = strings.ToLower(name)
	}
	var found []string
	err := s.db.NewSelect().Model((*dbPackage)(nil)).
		ColumnExpr("DISTINCT lower(p.vendor || '/' || p.name)").
		Where("p.tenant_id = ?", tenantID).
		Where("lower(p.vendor || '/' || p.name) IN (?)", bun.List(lowered)).
		Scan(ctx, &found)
	if err != nil {
		return nil, err
	}
	hosted := make(map[string]bool, len(found))
	for _, name := range found {
		hosted[name] = true
	}
	for i, name := range names {
		if hosted[lowered[i]] {
			out[name] = true
		}
	}
	return out, nil
}

var _ composerpackage.Store = (*Store)(nil)
