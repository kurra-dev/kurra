// Package postgres is the PostgreSQL implementation of
// rubygemspackage.Store, built on bun.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"

	"github.com/kurra-dev/kurra/internal/rubygemspackage"
)

type dbPackage struct {
	bun.BaseModel `bun:"table:rubygems_packages,alias:p"`

	ID        string    `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	TenantID  string    `bun:"tenant_id,notnull"`
	Name      string    `bun:"name,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull,default:now()"`
}

type dbVersion struct {
	bun.BaseModel `bun:"table:rubygems_package_versions,alias:v"`

	ID            string                       `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	PackageID     string                       `bun:"package_id,notnull"`
	Version       string                       `bun:"version,notnull"`
	Platform      string                       `bun:"platform,notnull"`
	Dependencies  []rubygemspackage.Dependency `bun:"dependencies,type:jsonb,notnull"`
	RubyVersion   string                       `bun:"ruby_version,notnull"`
	ContentDigest string                       `bun:"content_digest,notnull"`
	SizeBytes     int64                        `bun:"size_bytes,notnull"`
	Yanked        bool                         `bun:"yanked,notnull"`
	CreatedAt     time.Time                    `bun:"created_at,notnull,default:now()"`
}

func (v dbVersion) toDomain() rubygemspackage.Version {
	return rubygemspackage.Version{
		ID: v.ID, Version: v.Version, Platform: v.Platform, Dependencies: v.Dependencies,
		RubyVersion: v.RubyVersion, ContentDigest: v.ContentDigest, SizeBytes: v.SizeBytes,
		Yanked: v.Yanked, CreatedAt: v.CreatedAt,
	}
}

// Store implements rubygemspackage.Store.
type Store struct {
	db *bun.DB
}

// New wraps an already-connected, already-migrated database.
func New(database *bun.DB) *Store {
	return &Store{db: database}
}

func (s *Store) getPackageRow(ctx context.Context, db bun.IDB, tenantID, name string) (dbPackage, error) {
	var row dbPackage
	err := db.NewSelect().Model(&row).Where("tenant_id = ?", tenantID).Where("name = ?", name).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return dbPackage{}, rubygemspackage.ErrNotFound
	}
	return row, err
}

func (s *Store) ListVersions(ctx context.Context, tenantID, name string) ([]rubygemspackage.Version, error) {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, name)
	if err != nil {
		return nil, err
	}
	var rows []dbVersion
	if err := s.db.NewSelect().Model(&rows).Where("package_id = ?", pkg.ID).Order("created_at").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]rubygemspackage.Version, len(rows))
	for i, r := range rows {
		out[i] = r.toDomain()
	}
	return out, nil
}

type joinedRow struct {
	Name string `bun:"name"`
	dbVersion
}

func (s *Store) ListAllVersions(ctx context.Context, tenantID string) ([]rubygemspackage.NamedVersion, error) {
	var rows []joinedRow
	err := s.db.NewSelect().
		TableExpr("rubygems_package_versions AS v").
		ColumnExpr("p.name AS name, v.*").
		Join("JOIN rubygems_packages AS p ON p.id = v.package_id").
		Where("p.tenant_id = ?", tenantID).
		OrderExpr("p.name, v.created_at").
		Scan(ctx, &rows)
	if err != nil {
		return nil, err
	}
	out := make([]rubygemspackage.NamedVersion, len(rows))
	for i, r := range rows {
		out[i] = rubygemspackage.NamedVersion{Name: r.Name, Version: r.toDomain()}
	}
	return out, nil
}

func (s *Store) GetByFilename(ctx context.Context, tenantID, filename string) (rubygemspackage.NamedVersion, error) {
	var row joinedRow
	err := s.db.NewSelect().
		TableExpr("rubygems_package_versions AS v").
		ColumnExpr("p.name AS name, v.*").
		Join("JOIN rubygems_packages AS p ON p.id = v.package_id").
		Where("p.tenant_id = ?", tenantID).
		Where("p.name || '-' || v.version || CASE WHEN v.platform = 'ruby' THEN '' ELSE '-' || v.platform END || '.gem' = ?", filename).
		Scan(ctx, &row)
	if errors.Is(err, sql.ErrNoRows) {
		return rubygemspackage.NamedVersion{}, rubygemspackage.ErrNotFound
	}
	if err != nil {
		return rubygemspackage.NamedVersion{}, err
	}
	return rubygemspackage.NamedVersion{Name: row.Name, Version: row.toDomain()}, nil
}

// PutVersion find-or-creates the gem row, inserts v, then runs store before
// commit — see rubygemspackage.Store. ON CONFLICT DO NOTHING makes
// concurrent first pushes wait for each other instead of failing, and a
// unique violation on the version insert is translated to ErrVersionExists.
func (s *Store) PutVersion(ctx context.Context, tenantID, name string, v rubygemspackage.Version, store func(ctx context.Context) error) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		newPkg := dbPackage{TenantID: tenantID, Name: name}
		if _, err := tx.NewInsert().Model(&newPkg).On("CONFLICT (tenant_id, name) DO NOTHING").Exec(ctx); err != nil {
			return err
		}
		pkg, err := s.getPackageRow(ctx, tx, tenantID, name)
		if err != nil {
			return err
		}
		row := dbVersion{
			PackageID: pkg.ID, Version: v.Version, Platform: v.Platform, Dependencies: v.Dependencies,
			RubyVersion: v.RubyVersion, ContentDigest: v.ContentDigest, SizeBytes: v.SizeBytes,
		}
		if row.Dependencies == nil {
			row.Dependencies = []rubygemspackage.Dependency{}
		}
		if _, err := tx.NewInsert().Model(&row).Exec(ctx); err != nil {
			if isUniqueViolation(err) {
				return rubygemspackage.ErrVersionExists
			}
			return err
		}
		return store(ctx)
	})
}

func (s *Store) SetYanked(ctx context.Context, tenantID, name, version, platform string, yanked bool) error {
	pkg, err := s.getPackageRow(ctx, s.db, tenantID, name)
	if err != nil {
		return err
	}
	res, err := s.db.NewUpdate().Model((*dbVersion)(nil)).
		Set("yanked = ?", yanked).
		Where("package_id = ?", pkg.ID).
		Where("version = ?", version).
		Where("platform = ?", platform).
		Exec(ctx)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return rubygemspackage.ErrNotFound
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr pgdriver.Error
	return errors.As(err, &pgErr) && pgErr.Field('C') == "23505"
}

var _ rubygemspackage.Store = (*Store)(nil)
