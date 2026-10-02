// Package postgres is the PostgreSQL implementation of npmpackage.Store,
// built on bun (github.com/uptrace/bun).
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/npmpackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:npm_packages,alias:p"`

	ID        string            `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string            `bun:"tenant_id,notnull"`
	Name      string            `bun:"name,notnull"`
	DistTags  map[string]string `bun:"dist_tags,type:jsonb"`
	CreatedAt time.Time         `bun:"created_at,notnull,default:now()"`
	UpdatedAt time.Time         `bun:"updated_at,notnull,default:now()"`
}

func (p dbPackage) toDomain() npmpackage.Package {
	return npmpackage.Package{
		ID:        p.ID,
		TenantID:  p.TenantID,
		Name:      p.Name,
		DistTags:  p.DistTags,
		CreatedAt: p.CreatedAt,
		UpdatedAt: p.UpdatedAt,
	}
}

type dbVersion struct {
	bun.BaseModel `bun:"table:npm_package_versions,alias:v"`

	ID            string         `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	PackageID     string         `bun:"package_id,notnull"`
	Version       string         `bun:"version,notnull"`
	Manifest      map[string]any `bun:"manifest,type:jsonb"`
	ContentDigest string         `bun:"content_digest,notnull"`
	Shasum        string         `bun:"shasum,notnull"`
	Integrity     string         `bun:"integrity,notnull"`
	SizeBytes     int64          `bun:"size_bytes,notnull"`
	Deprecated    string         `bun:"deprecated,notnull"`
	CreatedAt     time.Time      `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() npmpackage.Version {
	return npmpackage.Version{
		ID:            v.ID,
		Version:       v.Version,
		Manifest:      v.Manifest,
		ContentDigest: v.ContentDigest,
		Shasum:        v.Shasum,
		Integrity:     v.Integrity,
		SizeBytes:     v.SizeBytes,
		Deprecated:    v.Deprecated,
		CreatedAt:     v.CreatedAt,
	}
}

// Store implements npmpackage.Store against a *bun.DB opened with
// internal/db.Connect, after internal/db.Migrate has applied the schema.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) GetPackage(ctx context.Context, tenantID, name string) (npmpackage.Package, error) {
	row := new(dbPackage)
	err := s.db.NewSelect().Model(row).
		Where("tenant_id = ?", tenantID).
		Where("name = ?", name).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return npmpackage.Package{}, npmpackage.ErrNotFound
	}
	if err != nil {
		return npmpackage.Package{}, err
	}
	return row.toDomain(), nil
}

// HostedNames implements npmpackage.Store.
func (s *Store) HostedNames(ctx context.Context, tenantID string, names []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if len(names) == 0 {
		return out, nil
	}
	var found []string
	err := s.db.NewSelect().Model((*dbPackage)(nil)).
		Column("name").
		Where("tenant_id = ?", tenantID).
		Where("name IN (?)", bun.List(names)).
		Scan(ctx, &found)
	if err != nil {
		return nil, err
	}
	for _, name := range found {
		out[name] = true
	}
	return out, nil
}

// PublishVersion find-or-creates the package row, inserts v, then runs
// store before commit — see npmpackage.Store. ON CONFLICT DO NOTHING makes
// concurrent first publishes wait for each other instead of failing, and a
// unique violation on the version insert is translated to ErrVersionExists.
func (s *Store) PublishVersion(ctx context.Context, tenantID, name string, v npmpackage.Version, store func(ctx context.Context) error) (npmpackage.Package, npmpackage.Version, error) {
	var pkgRow dbPackage
	var verRow dbVersion

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, Name: name, DistTags: map[string]string{}}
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
			Manifest:      v.Manifest,
			ContentDigest: v.ContentDigest,
			Shasum:        v.Shasum,
			Integrity:     v.Integrity,
			SizeBytes:     v.SizeBytes,
		}
		if _, err := tx.NewInsert().Model(&verRow).Returning("*").Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return npmpackage.ErrVersionExists
			}
			return err
		}
		return store(ctx)
	})
	if err != nil {
		return npmpackage.Package{}, npmpackage.Version{}, err
	}
	return pkgRow.toDomain(), verRow.toDomain(), nil
}

func (s *Store) GetVersion(ctx context.Context, tenantID, name, version string) (npmpackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, name)
	if err != nil {
		return npmpackage.Version{}, err
	}

	row := new(dbVersion)
	err = s.db.NewSelect().Model(row).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return npmpackage.Version{}, npmpackage.ErrNotFound
	}
	if err != nil {
		return npmpackage.Version{}, err
	}
	return row.toDomain(), nil
}

func (s *Store) ListVersions(ctx context.Context, tenantID, name string) ([]npmpackage.Version, error) {
	pkg, err := s.GetPackage(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}

	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).Where("package_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]npmpackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

func (s *Store) SetDeprecated(ctx context.Context, tenantID, name, version, message string) error {
	pkg, err := s.GetPackage(ctx, tenantID, name)
	if err != nil {
		return err
	}

	res, err := s.db.NewUpdate().Model((*dbVersion)(nil)).
		Set("deprecated = ?", message).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Exec(ctx)
	if err != nil {
		return err
	}
	return rowsAffectedOrNotFound(res)
}

// SetDistTag verifies version is an already-published version of name,
// then read-modify-writes it into the package's dist_tags jsonb column —
// in one transaction, so a concurrent SetDistTag for a different tag on
// the same package can't clobber this one's write (a plain UPDATE ... SET
// dist_tags = <new full map> read outside a transaction could lose a
// concurrent writer's update; jsonb_set applied inside the transaction
// against the current row avoids that race).
func (s *Store) SetDistTag(ctx context.Context, tenantID, name, tag, version string) (npmpackage.Package, error) {
	var pkgRow dbPackage

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := tx.NewSelect().Model(&pkgRow).
			Where("tenant_id = ?", tenantID).
			Where("name = ?", name).
			Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return npmpackage.ErrNotFound
			}
			return err
		}

		exists, err := tx.NewSelect().Model((*dbVersion)(nil)).
			Where("package_id = ?", pkgRow.ID).
			Where("version = ?", version).
			Exists(ctx)
		if err != nil {
			return err
		}
		if !exists {
			return npmpackage.ErrNotFound
		}

		_, err = tx.NewUpdate().Model(&pkgRow).
			Set("dist_tags = jsonb_set(dist_tags, ARRAY[?]::text[], to_jsonb(?::text), true)", tag, version).
			Set("updated_at = now()").
			Where("id = ?", pkgRow.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return npmpackage.Package{}, err
	}
	return pkgRow.toDomain(), nil
}

func (s *Store) DeleteDistTag(ctx context.Context, tenantID, name, tag string) (npmpackage.Package, error) {
	var pkgRow dbPackage

	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := tx.NewSelect().Model(&pkgRow).
			Where("tenant_id = ?", tenantID).
			Where("name = ?", name).
			Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return npmpackage.ErrNotFound
			}
			return err
		}
		if _, ok := pkgRow.DistTags[tag]; !ok {
			return npmpackage.ErrNotFound
		}

		_, err := tx.NewUpdate().Model(&pkgRow).
			Set("dist_tags = dist_tags - ?::text", tag).
			Set("updated_at = now()").
			Where("id = ?", pkgRow.ID).
			Returning("*").
			Exec(ctx)
		return err
	})
	if err != nil {
		return npmpackage.Package{}, err
	}
	return pkgRow.toDomain(), nil
}

// UnpublishVersion removes one version; if it was the package's last
// remaining one, the package row goes too — matching real npm's own
// "unpublishing the last version unpublishes the package" behavior.
func (s *Store) UnpublishVersion(ctx context.Context, tenantID, name, version string) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var pkgRow dbPackage
		if err := tx.NewSelect().Model(&pkgRow).
			Where("tenant_id = ?", tenantID).
			Where("name = ?", name).
			Scan(ctx); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return npmpackage.ErrNotFound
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

func (s *Store) UnpublishPackage(ctx context.Context, tenantID, name string) error {
	res, err := s.db.NewDelete().Model((*dbPackage)(nil)).
		Where("tenant_id = ?", tenantID).
		Where("name = ?", name).
		Exec(ctx)
	if err != nil {
		return err
	}
	return rowsAffectedOrNotFound(res)
}

func rowsAffectedOrNotFound(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return npmpackage.ErrNotFound
	}
	return nil
}

// isUniqueViolation reports whether err is a Postgres unique-violation
// (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ npmpackage.Store = (*Store)(nil)
